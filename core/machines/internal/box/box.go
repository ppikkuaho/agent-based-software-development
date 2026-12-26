// Package box knows how a program is kept in a box on this Mac, and which places are open
// there. macOS holds whatever the program starts to it too, and goes by the real place of
// a file, whatever the command says.
package box

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Mac says whether this machine has boxes. Only a test sets it.
var Mac = runtime.GOOS == "darwin"

// Program is what macOS has for it, by its full path: a profile of the shell may set PATH.
// Only a test sets it.
var Program = "/usr/bin/sandbox-exec"

// Projects is what the box asks about them, also inside an act.
type Projects struct {
	Names func() []string
	At    func(project string) (string, error) // the person's folder; an error: it has none now
	Pages func(project string) string
}

// Box has the setting box.json in own, the folder of Machines. Without it there is no box.
type Box struct {
	own, core string
	home      string // where commands have their caches and settings, by HOME: in a trial a stand-in
	account   string // where the user's files lie, whatever HOME says
	projects  Projects
}

func New(own string, projects Projects) *Box {
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}
	who, err := user.Current()
	if err != nil {
		panic(err)
	}
	return &Box{own, filepath.Dir(own), home, who.HomeDir, projects}
}

func (b *Box) file() string { return filepath.Join(b.own, "box.json") }

// lists are the places that the setting opens beside those that are always open, and what
// it shuts whatever opens it, but for a command's own places.
type lists struct {
	Read, Write []string
	Shut        []string `json:"-"` // It holds for all projects, so under the name of one it is an unknown word.
}

// Words go before a command of the project, whose own places these are. None: no box.
func (b *Box) Words(project string, own ...string) []string {
	set, shut, err := b.setting(project)
	if err != nil {
		log.Print(err)
	}
	return b.words(project, own, set, shut)
}

// Line has a shell run command behind the words, with the same output and exit as without
// them. Without words, or without a command, it is command itself.
func Line(words []string, command string) string {
	if len(words) == 0 || command == "" {
		return command
	}
	// The holder has a line of its own before a command, so Bash counts from the second one.
	return "exec " + Quoted(append(words[:len(words):len(words)], "/bin/bash", "-c", "\n"+command)...)
}

// Quoted gives the words as a shell reads them.
func Quoted(words ...string) string {
	var quoted []string
	for _, word := range words {
		quoted = append(quoted, "'"+strings.ReplaceAll(word, "'", `'\''`)+"'")
	}
	return strings.Join(quoted, " ")
}

// shut is what the box keeps from a command.
type shut int

const (
	nothing shut = iota
	writing
	reading // and writing
	most    // and what is always open otherwise, but for what a command needs to begin
)

func (b *Box) words(project string, own []string, set lists, shut shut) []string {
	if shut == nothing {
		return nil
	}
	// The paths are parameters, so that no letter in one can mean anything to the profile.
	words, n := []string{Program}, 0
	each := func(form string, paths ...string) (said string) {
		for _, path := range paths {
			words = append(words, "-D", fmt.Sprintf("P%d=%s", n, real(path)))
			said += fmt.Sprintf(form, n)
			n++
		}
		return said
	}
	places := func(paths ...string) string { return each(` (subpath (param "P%d"))`, paths...) }
	sockets := func(paths ...string) string { return each(` (remote unix-socket (subpath (param "P%d")))`, paths...) }
	in := func(path string) string { return filepath.Join(b.home, path) }

	write := append([]string{"/dev", "/private/tmp", "/private/var/folders", in("Library/Caches/go-build"), in("go")}, own...)
	read := []string{in(".gitconfig"), in(".config/git")}
	if shut == most { // The programs, the repositories that clones borrow from, and the settings of ssh.
		for _, needed := range []string{"housekeeping/versions", "projects", "agents/ssh"} {
			read = append(read, filepath.Join(b.core, needed))
		}
	} else {
		read = append(read, b.core)
		if project != "" {
			write = append(write, b.projects.Pages(project))
			if folder, err := b.projects.At(project); err == nil { // One that is away is simply not open.
				read = append(read, filepath.Join(folder, ".gui2")) // The rest of it is the person's; agents have clones.
			}
		}
	}
	write = append(write, set.Write...)
	profile := "(version 1) (allow default) (deny file-write*) (allow file-write*" + places(write...) + ")"
	if shut >= reading {
		users := places(b.home, b.account, "/Volumes")
		profile += " (deny file-read*" + users + ") (allow file-read-metadata" + users + ")" +
			" (allow file-read*" + places(append(append(read, write...), set.Read...)...) + ")"
		// macOS goes by the last rule that fits, so what is shut stands behind what is open.
		words = append(words, "-D", "CORE="+real(b.core))
		closed := ` (regex (string-append "^" (regex-quote (param "CORE")) "/[^/]+/cache(/|$)"))` + places(set.Shut...)
		profile += " (deny file-read* file-write*" + closed + ") (allow file-read-metadata" + closed + ")"
		if len(own) > 0 { // Without a place the rule would open everything.
			profile += " (allow file-read* file-write*" + places(own...) + ")"
		}
		profile += ` (deny file-read* (subpath "/Library/Keychains"))` +
			// Logins stand in the environment of the user's programs. The first two and the third
			// shut it only together. The last shuts their memory. With all of process-info shut
			// lsof finds nothing.
			" (deny process-info-pidinfo) (allow process-info-pidinfo (target same-sandbox))" +
			` (deny sysctl-read (sysctl-name-prefix "kern.procargs"))` +
			" (deny mach-priv-task-port)"
	}
	// Whoever was started outside the box carries out there what it is asked for: a tmux, the
	// user's ssh-agent, this Mac by ssh, and macOS itself, which starts what launchctl names.
	// mDNSResponder knows the names in the network.
	profile += " (deny network-outbound (remote unix-socket))" +
		" (allow network-outbound" + sockets(append(write, filepath.Join(b.core, "core.sock"), "/private/var/run/mDNSResponder")...) + ")" +
		" (deny network-outbound" + sockets(fmt.Sprint("/private/tmp/tmux-", os.Getuid()), filepath.Join(b.core, "tmux.sock")) +
		` (remote unix-socket (regex #"^/private/tmp/com\.apple\.launchd\.")) (remote ip "localhost:22"))` +
		" (deny process-exec (literal \"/bin/launchctl\"))"
	// The services of macOS do the same: they write settings, erase disks, open programs, and
	// read the clipboard. Whoever changes this list runs trial.py in the box on a Mac.
	profile += " (deny mach-lookup) (allow mach-lookup" +
		` (global-name "com.apple.system.opendirectoryd.libinfo")` + // who a user number is: ssh
		` (global-name "com.apple.system.opendirectoryd.membership")` + // the groups: tests on this Mac
		` (global-name "com.apple.bsd.dirhelper")` + // the temporary folder: cc and swiftc
		` (global-name "com.apple.sysmond")` + // pgrep
		` (global-name "com.apple.trustd.agent")` + // certificates: https from Go
		// No service of macOS: the parts of a headless browser find each other there.
		` (global-name-prefix "org.chromium.Chromium.MachPortRendezvousServer."))` +
		// Without the first, defaults write says that it has written. The second is shut by the
		// list already, and lets macOS be asked about it without an event.
		" (deny user-preference-write) (deny appleevent-send)"
	return append(words, "-p", profile)
}

// setting is read anew each time, so a change holds from the next turn on. With an error
// nobody knows what the user wanted shut, so only what a command needs to begin is open:
// that is never more than they have allowed.
func (b *Box) setting(project string) (lists, shut, error) {
	text, err := os.ReadFile(b.file())
	if !Mac || errors.Is(err, fs.ErrNotExist) {
		return lists{}, nothing, nil
	}
	var said map[string]lists
	if err == nil {
		said, err = b.understand(text)
	}
	if err != nil {
		return lists{}, most, fmt.Errorf("%s cannot be understood, so only what a command needs to begin is open: %w", b.file(), err)
	}
	all, its, shut := said[""], said[b.called(project)], writing
	if all.Read != nil { // One under a project alone would shut reading for the others too.
		shut = reading
	}
	return lists{append(all.Read, its.Read...), append(all.Write, its.Write...), all.Shut}, shut, nil
}

// called is the name of a project in the setting, that of its pages. "": no project.
func (b *Box) called(project string) string {
	if project == "" {
		return ""
	}
	return filepath.Base(b.projects.Pages(project))
}

// understand gives the lists of each project that has some, and as "" those for all.
func (b *Box) understand(text []byte) (map[string]lists, error) {
	var words map[string]json.RawMessage
	if err := json.Unmarshal(text, &words); err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, project := range b.projects.Names() {
		known[b.called(project)] = true
	}
	said, all := map[string]lists{}, lists{}
	for word, value := range words {
		var err error
		switch {
		case word == "read":
			err = json.Unmarshal(value, &all.Read)
		case word == "write":
			err = json.Unmarshal(value, &all.Write)
		case word == "shut":
			err = json.Unmarshal(value, &all.Shut)
		case known[word]:
			var its lists
			strict := json.NewDecoder(strings.NewReader(string(value)))
			strict.DisallowUnknownFields()
			err = strict.Decode(&its)
			said[word] = its
		default:
			err = errors.New("it is neither read nor write nor shut nor a project")
		}
		if err != nil {
			return nil, fmt.Errorf("%q: %w", word, err)
		}
	}
	said[""] = all
	for _, l := range said {
		all := slices.Concat(l.Read, l.Write, l.Shut)
		if err := cmp.Or(narrow(all, b.home), narrow(all, b.account), narrow(l.Write, b.file())); err != nil {
			return nil, err
		}
	}
	return said, nil
}

// narrow is an error if one of the places is no absolute path, or has kept in it or is it.
func narrow(places []string, kept string) error {
	for _, place := range places {
		if !filepath.IsAbs(place) {
			return fmt.Errorf("%q is no absolute path", place)
		}
		there, err := os.Stat(place)
		for at := real(kept); err == nil; at = filepath.Dir(at) {
			// Not by the letters: a Mac finds a folder with other capitals too.
			if above, err := os.Stat(at); err == nil && os.SameFile(there, above) {
				return fmt.Errorf("%q is too wide: %s lies in it", place, kept)
			}
			if at == filepath.Dir(at) {
				break
			}
		}
	}
	return nil
}

// real is where path leads, because macOS goes by that. What is not there yet, it takes
// as it is.
func real(path string) string {
	if at, err := filepath.EvalSymlinks(path); err == nil {
		return at
	}
	if path == filepath.Dir(path) {
		return path
	}
	return filepath.Join(real(filepath.Dir(path)), filepath.Base(path))
}

// Stands says in one line whether the box holds now. It tries that, because a state that
// is remembered can be wrong; so nobody calls it in an act.
func (b *Box) Stands() string {
	set, shut, slip := b.setting("")
	if shut == nothing {
		return "The box is off"
	}
	// Machines' own folder is never open, and the user's home only while reading is.
	tried := filepath.Join(b.own, "box-tried")
	try := append(b.words("", nil, set, shut), "/bin/sh", "-c",
		`touch "$0" && echo written; ls "$1" > /dev/null && echo read; echo ran`, tried, b.account)
	out, err := exec.Command(try[0], try[1:]...).Output()
	os.Remove(tried)
	said := "The box holds for writing"
	switch got := string(out); {
	case err == nil && got == "ran\n" && shut >= reading:
		said += " and reading"
	case err == nil && got == "read\nran\n" && shut == writing:
	default:
		said = "The box DOES NOT HOLD: tell the manager"
	}
	if slip != nil {
		said += ". " + slip.Error()
	}
	return said
}
