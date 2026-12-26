package places

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"core/machines/internal/holder"
)

// The machines of the pool, and all that knows it and ssh. Two programs belong to
// each place, and both go on when this one ends: offload, which has asked for it
// and waits until its job has ended, and ssh, which leads the socket on this Mac
// to that of the holder there. NAME.log and NAME.ssh have their words.

// job is what the pool runs for a place, in the folder with holder.py: job NAME
// PROCESSORS. If the pool starts it a second time, it ends. $BASE is a folder that
// stays on the machine, always the same one for what is sent from one folder here.
// If only offload was lost, the old holder still has the lock: the new job ends,
// and the old one is found where it was.
const job = `! grep -q "^NumJobStarts = [1-9]" "$_CONDOR_JOB_AD" || exit 0
echo "` + placed + `$BASE"
exec 9>"$BASE/$1.lock" && flock -w 2 9 || exit 0
exec python3 holder.py "$BASE" "$1" "$2" ` + idle

const placed = "core has a place in "

// request asks the pool for the place, unless that is still under way.
func (p *Places) request(machine, name string, processors int) error {
	folder := filepath.Join(p.folder, machine)
	send := filepath.Join(folder, "send") // offload sends all that is in there.
	if err := os.MkdirAll(send, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(send, "holder.py"), holder.Program, 0600); err != nil {
		return err
	}
	return keep(send, filepath.Join(folder, name+".log"), "offload", machine, "--project", "gui2", "-n", "core-holder",
		"--class", "background", "--resumable", "--ncpus", strconv.Itoa(processors), "--mem", "1G", "--wait-for-memory", "--no-memory-retry",
		"-o", filepath.Join(folder, name+".back"), "--", "bash", "-c", job, "job", name, strconv.Itoa(processors))
}

// given says in which folder on the machine the pool has given the place.
func (p *Places) given(machine, name string) (string, error) {
	words, err := os.ReadFile(filepath.Join(p.folder, machine, name+".log"))
	if err != nil {
		return "", err
	}
	_, after, _ := bytes.Cut(words, []byte("\n"+placed))
	folder, _, whole := bytes.Cut(after, []byte("\n"))
	if !whole {
		return "", errors.New("the pool has not given the place yet")
	}
	return string(folder), nil
}

// The last word of offload, once the pool has cleared a place away, and what it says
// before that if the place went over its memory.
const (
	removed    = "\noffload: removed "
	overMemory = "Job has gone over cgroup memory limit"
)

// says tells whether offload has said this of the place with the ID machine/name/token.
func (p *Places) says(id, what string) bool {
	words, _ := os.ReadFile(filepath.Join(p.folder, path.Dir(id)+".log"))
	return bytes.Contains(words, []byte(what))
}

// ssh is how every ssh of ours begins. It ends within a minute if the machine does
// not answer or goes away, whatever ~/.ssh/config says: a shared connection would have
// the limits of the one that opened it. Who the machine is comes from ~/.ssh/config.
const ssh = "ssh -o ControlPath=none -o BatchMode=yes -o ConnectTimeout=20 -o ConnectionAttempts=1 " +
	"-o ServerAliveInterval=10 -o ServerAliveCountMax=3"

// connect leads the place's socket to its holder, unless that is still under way.
// The connection ends some seconds after the holder, so that a place that is gone
// is not asked for all the time.
func (p *Places) connect(place Place, name string) error {
	there := path.Join(place.folder, name)
	return keep("", filepath.Join(p.folder, place.Machine, name+".ssh"), append(strings.Fields(ssh), "-o", "StreamLocalBindUnlink=yes",
		"-L", place.Socket+":"+there+".sock", place.Machine, "flock -s "+there+".lock true; sleep 5")...)
}

// push brings the commit into the project's repository on the machine and makes that
// if there is none. Its branch there keeps the commit until this place gets another. Git
// there waits for its tidying, as ours does here, and hears of that only by its own setting.
func (p *Place) push(project, from, commit string) error {
	p.Repository = path.Join(p.folder, fmt.Sprintf("%.6x.git", sha256.Sum256([]byte(project))))
	out, err := exec.Command("git", "-c", "core.hooksPath=/dev/null", "-c", "core.sshCommand="+ssh, "--git-dir", from, "push", "--quiet", "--force",
		"--receive-pack=git init --quiet --bare "+p.Repository+" && git -c maintenance.autoDetach=false receive-pack",
		p.Machine+":"+p.Repository, commit+":refs/heads/place-"+p.name()).CombinedOutput()
	if err != nil {
		return fmt.Errorf("bring %s to %s: %w: %s", commit, p.Machine, err, out)
	}
	return nil
}

// keep starts the command in folder, unless the one before it is still at work. The
// command goes on when this program ends. The file words gets what it says, and is
// locked as long as it runs.
func keep(folder, words string, command ...string) error {
	file, err := os.OpenFile(words, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := file.Truncate(0); err != nil {
		return err
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = folder, file, file
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // What went wrong is in the file.
	return nil
}
