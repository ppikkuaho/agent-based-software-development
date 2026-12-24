package sessions

/*
#include <ifaddrs.h>
#include <libproc.h>
#include <netinet/in.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

// Not in a header of macOS: 0 if the process may, 1 if not.
int sandbox_check(pid_t, const char *operation, int filter, ...);

// 2 means that the name is one of a service, the high bit that nothing is written to the log.
static int may_ask(pid_t pid, const char *name) {
	return sandbox_check(pid, "mach-lookup", 2 | 0x40000000, name) == 0;
}

// Whether the port cannot be had at this address. "again" leaves out a connection that has ended a moment ago.
static int refused(const struct sockaddr *address, int port, int again) {
	union { struct sockaddr any; struct sockaddr_in four; struct sockaddr_in6 six; } a;
	memcpy(&a, address, address->sa_len);
	a.four.sin_port = htons(port); // It lies at the same place in both.
	int s = socket(a.any.sa_family, SOCK_STREAM, 0), on = 1;
	setsockopt(s, IPPROTO_IPV6, IPV6_V6ONLY, &on, sizeof on);
	if (again)
		setsockopt(s, SOL_SOCKET, SO_REUSEADDR, &on, sizeof on);
	int failed = bind(s, &a.any, a.any.sa_len);
	close(s);
	return failed != 0;
}

static const struct sockaddr_in four = {.sin_len = sizeof four, .sin_family = AF_INET};
static const struct sockaddr_in6 six = {.sin6_len = sizeof six, .sin6_family = AF_INET6};

static int everywhere(int port, int again) {
	return refused((struct sockaddr *)&four, port, again) || refused((struct sockaddr *)&six, port, again);
}

// Whether anybody has the port, listening or connected, at all addresses or at one of them.
static int taken(int port) {
	if (!everywhere(port, 0))
		return 0;
	struct ifaddrs *all = NULL;
	int found = everywhere(port, 1) || getifaddrs(&all) != 0;
	for (struct ifaddrs *i = all; i && !found; i = i->ifa_next)
		if (i->ifa_addr && (i->ifa_addr->sa_family == AF_INET || i->ifa_addr->sa_family == AF_INET6))
			found = refused(i->ifa_addr, port, 1);
	freeifaddrs(all);
	return found;
}
*/
import "C"

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed sandbox.sb
var sandboxRules string

// mark is a name that only the rules of this sandbox allow.
func (s Sandbox) mark() string {
	text, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("gui2.sandbox.%x", sha256.Sum256(text))
}

// Command gives the words that go before a command, or the reason why the
// rules do not hold. What listens on this Mac now stays closed to it, so ask
// again for each turn.
func (s Sandbox) Command() ([]string, error) {
	person, err := user.Current()
	if err != nil {
		return nil, err
	}
	service, err := net.Listen("tcp", "127.0.0.1:0") // for the trial
	if err != nil {
		return nil, err
	}
	defer service.Close()
	ports := services()
	if _, port, _ := net.SplitHostPort(service.Addr().String()); !slices.Contains(ports, port) {
		return nil, errors.New("cannot see which services listen on this Mac")
	}
	rules, err := s.rules(ports)
	if err != nil {
		return nil, err
	}
	env, err := s.environment()
	if err != nil {
		return nil, err
	}
	words := slices.Concat([]string{"/usr/bin/env", "-i"}, env, []string{"/usr/bin/sandbox-exec", "-p", rules})
	if err = s.try(words, person.HomeDir, ports); err != nil {
		return nil, err
	}
	return words, nil
}

// rules is sandbox.sb for this sandbox.
func (s Sandbox) rules(services []string) (string, error) {
	if len(s.Write) == 0 { // A permission without a filter would open everything.
		return "", errors.New("the sandbox has no folder to write in")
	}
	filter := func(kind, path string) string { return "(" + kind + " " + strconv.Quote(path) + ") " }
	var read, write, itself, above, ports string
	for i, folder := range slices.Concat(s.Read, s.Write) {
		if err := realPath(folder); err != nil {
			return "", err
		}
		if i < len(s.Read) {
			read += filter("subpath", folder)
		} else {
			write += filter("subpath", folder)
			itself += filter("literal", folder)
		}
		for folder != "/" {
			folder = filepath.Dir(folder)
			above += filter("literal", folder)
		}
	}
	door := "/no door"
	if s.Door != "" {
		if err := realPath(filepath.Dir(s.Door)); err != nil {
			return "", err
		}
		door = s.Door
	}
	for _, port := range services {
		ports += fmt.Sprintf("(remote ip \"localhost:%s\") ", port)
	}
	return strings.NewReplacer("READ", read, "WRITE", write, "ITSELF", itself, "ABOVE", above, "PORTS", ports,
		"DOOR", filter("literal", door), "MARK", s.mark()).Replace(sandboxRules), nil
}

// realPath refuses another name of a folder than its own. The rules would not know it.
func realPath(folder string) error {
	path, err := filepath.EvalSymlinks(folder)
	if err == nil && path != folder {
		err = fmt.Errorf("the sandbox needs the real path of %s, %s", folder, path)
	}
	return err
}

// services are the ports on which something listens on this Mac, at whatever
// address: the rules call each address of this Mac localhost. macOS shows a
// person only who listens among the person's own processes. The services of
// root, such as the login from outside, show in that their port is taken.
func services() (ports []string) {
	taken := map[string]bool{}
	for port := 1; port < 1<<16; port++ {
		if C.taken(C.int(port)) != 0 {
			taken[strconv.Itoa(port)] = true
		}
	}
	// It also fails if it could not read one process. Command looks for a port that it knows.
	out, _ := exec.Command("/usr/sbin/lsof", "-nP", "-iTCP", "-FnT").Output()
	port := ""
	for _, line := range strings.Split(string(out), "\n") {
		if name, ok := strings.CutPrefix(line, "n"); ok {
			name, _, _ = strings.Cut(name, "->")
			port = name[strings.LastIndex(name, ":")+1:]
			delete(taken, port) // A mere connection stays open: its port can soon be one of the sandbox's own servers.
		} else if line == "TST=LISTEN" {
			ports = append(ports, port)
		}
	}
	ports = slices.AppendSeq(ports, maps.Keys(taken))
	slices.Sort(ports)
	return slices.Compact(ports)
}

// environment has the real folders of the compiler and of make before
// /usr/bin. The programs there of the same names only look for the real ones
// and keep the answer in a folder that is closed: errors, and seconds each time.
func (s Sandbox) environment() ([]string, error) {
	find := func(args ...string) (string, error) {
		out, err := exec.Command("/usr/bin/xcrun", args...).Output()
		if err != nil {
			return "", fmt.Errorf("cannot find the compiler: xcrun %s: %w", strings.Join(args, " "), err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	sdk, err := find("--show-sdk-path")
	if err != nil {
		return nil, err
	}
	var folders string
	for _, program := range []string{"clang", "make"} {
		path, err := find("--find", program)
		if err != nil {
			return nil, err
		}
		folders += filepath.Dir(path) + ":"
	}
	env := append(slices.Clone(s.Env), "SDKROOT="+sdk)
	for i, v := range env {
		if path, ok := strings.CutPrefix(v, "PATH="); ok {
			path = strings.Replace(":"+path+":", ":/usr/bin:", ":"+folders+"/usr/bin:", 1)
			env[i] = "PATH=" + path[1:len(path)-1]
		}
	}
	if s.Door != "" {
		env = append(env, "GUI2_DOOR="+s.Door)
	}
	return env, nil
}

// try runs a command with these words that has to be refused what is closed,
// and looks whether End would know it, and nobody else.
func (s Sandbox) try(words []string, home string, ports []string) error {
	cmd := exec.Command(words[0], append(words[1:], "/bin/bash", "-c", `
ls "$1" >/dev/null 2>&1 && echo "the home folder can be read"
for port in $2; do
	{ : </dev/tcp/127.0.0.1/$port; } && echo "port $port is open"
done 2>&1 | grep -v "Operation not permitted"
shift 2
for folder; do [ -w "$folder" ] || echo "$folder cannot be written"; done
echo tried; read`, "try", home, strings.Join(ports, " "))...)
	cmd.Args = append(cmd.Args, s.Write...)
	cmd.Dir = "/"
	var said, failed strings.Builder
	cmd.Stderr = &failed
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(out)
	ended := false
	for !ended && lines.Scan() {
		if ended = lines.Text() == "tried"; !ended {
			said.WriteString(lines.Text() + "\n")
		}
	}
	if ended && (!inside(cmd.Process.Pid, s.mark()) || inside(syscall.Getpid(), s.mark())) {
		said.WriteString("its processes cannot be told from others\n")
	}
	in.Close()
	_ = cmd.Wait() // read finds nothing, so the status says nothing.
	if why := strings.TrimSpace(said.String() + failed.String()); !ended || why != "" {
		return fmt.Errorf("the rules of the sandbox do not hold: %s", why)
	}
	return nil
}

// End ends everything that still runs in the sandbox, also what has detached
// itself. It returns once nothing is left, or says that something is.
func (s Sandbox) End() error {
	mark, pids := s.mark(), make([]C.int, 1<<17)
	size := C.int(len(pids)) * C.int(unsafe.Sizeof(pids[0]))
	// Two looks have to find nothing: a process can begin another just before it ends.
	for end, clean := time.Now().Add(10*time.Second), 0; clean < 2; clean++ {
		n := C.proc_listallpids(unsafe.Pointer(&pids[0]), size)
		if n <= 0 {
			return errors.New("cannot see which processes run on this Mac")
		}
		for _, pid := range pids[:n] {
			if !inside(int(pid), mark) {
				continue
			}
			if time.Now().After(end) {
				return fmt.Errorf("process %d still runs in the sandbox", pid)
			}
			_ = syscall.Kill(int(pid), syscall.SIGKILL) // It can have ended by itself. The next look tells.
			clean = -1
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// inside says whether the process is in the sandbox with this mark. One
// without rules, or with others, may also ask for a name that nobody has.
// That name comes first: a process can enter another sandbox between the two
// questions. Rules never go away, so one that is refused it has its final ones.
func inside(pid int, mark string) bool {
	own, other := C.CString(mark), C.CString(mark+".other")
	defer C.free(unsafe.Pointer(own))
	defer C.free(unsafe.Pointer(other))
	return C.may_ask(C.pid_t(pid), other) == 0 && C.may_ask(C.pid_t(pid), own) != 0
}
