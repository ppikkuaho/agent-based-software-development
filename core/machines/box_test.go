package machines_test

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"core/machines"
	"core/machines/internal/box"
	"core/storage"
)

// Protects the user's files: a box that opens more than they have allowed, or that is off
// while everybody believes it is on, shows itself to nobody. What macOS makes of the words
// is tried on a Mac.
func TestBoxOpensOnlyWhatTheUserHasAllowed(t *testing.T) {
	defer func(before bool) { box.Mac = before }(box.Mac)
	box.Mac = true
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home) // a stand-in, as in a trial: the user's files lie in the home of the account
	who, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	account, err := filepath.EvalSymlinks(who.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func(before string) { box.Program = before }(box.Program)
	box.Program = home + "/sandbox-exec"
	core := home + "/share/core"
	write := func(path, text string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(text), 0700)); err != nil {
			t.Fatal(err)
		}
	}
	// In place of the box of macOS: "shuts" has what it refuses, of "written" and "read". Only
	// the home of the account may be tried, and home stands for it: the test can be in a box itself.
	write(home+"/sandbox-exec", `#!/bin/bash
while [ "$1" != -p ]; do shift; done; shift 2
[ -e "$HOME/broken" ] && exit 65
[ "$5" = "`+who.HomeDir+`" ] || exit 64
set -- "${@:1:4}" "$HOME"
grep -q written "$HOME/shuts" && set -- "${@:1:3}" /nowhere/x "$5"
grep -q read "$HOME/shuts" && set -- "${@:1:4}" /nowhere
exec "$@"
`)
	store, err := storage.Open(core)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	door := machines.New(store, machines.Projects{
		Names: func() []string { return []string{"/r/a.git", "/r/b.git"} },
		Pages: func(project string) string { return home + "/pages/" + filepath.Base(project)[:1] },
		At: func(project string) (string, error) {
			if project == "/r/b.git" {
				return "", errors.New("away")
			}
			return home + "/work/a", nil
		},
	}, nil)
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	words := func(project string) (words []string) {
		store.Act(func(a *storage.Act) error {
			words = door.Box(a, door.Folder(a, project, "x", ""), core+"/agents/sessions/x")
			return nil
		})
		return words
	}
	// open gives the places behind a rule of the profile, one on each line.
	open := func(words []string, rule string) string {
		_, after, _ := strings.Cut(words[len(words)-1], "("+rule+" ")
		said := regexp.MustCompile(` \((allow|deny) `).Split(after, 2)[0]
		var all string
		for _, m := range regexp.MustCompile(`P\d+`).FindAllString(said, -1) {
			for _, word := range words {
				if path, ok := strings.CutPrefix(word, m+"="); ok {
					all += path + "\n"
				}
			}
		}
		return all
	}
	places := func(paths ...string) string {
		var all string
		for _, path := range paths {
			all += strings.NewReplacer("~", home, "CORE", core).Replace(path) + "\n"
		}
		return all
	}
	const off, writing, both, not = "The box is off", "The box holds for writing", "The box holds for writing and reading", "The box DOES NOT HOLD: tell the manager"
	stands := func(shuts, want string) {
		t.Helper()
		write(home+"/shuts", shuts)
		if got := door.BoxStands(); got != want && !strings.HasPrefix(got, want+". ") {
			t.Errorf("with a box that shuts %q core use says %q, not %q", shuts, got, want)
		}
		if _, err := os.Stat(core + "/machines/box-tried"); err == nil {
			t.Error("what was tried stays")
		}
	}

	if got := words("/r/a.git"); got != nil {
		t.Errorf("without a setting there are the words %q", got)
	}
	stands("", off)

	file := core + "/machines/box.json"
	always := func(project string) []string {
		return []string{"/dev", "/private/tmp", "/private/var/folders", "~/Library/Caches/go-build", "~/go", "CORE/agents/sessions/x", "FOLDER", "~/pages/" + project}
	}
	folder := regexp.MustCompile(regexp.QuoteMeta(core) + `/machines/folders/[0-9a-f]+/x`)
	check := func(project, rule string, want ...string) {
		t.Helper()
		got := folder.ReplaceAllString(open(words("/r/"+project+".git"), rule), "FOLDER")
		if got != places(want...) {
			t.Errorf("project %s, %s:\n%s\nnot\n%s", project, rule, got, places(want...))
		}
	}

	odd := `~/odd ") (allow default) ' \ name`
	write(home+"/real/file", "")
	if err := os.Symlink(home+"/real", home+"/link"); err != nil {
		t.Fatal(err)
	}
	quoted := strings.NewReplacer("~", home, `\`, `\\`, `"`, `\"`).Replace(odd)
	write(file, fmt.Sprintf(`{"write": [%q, "%s"], "a": {"write": [%q]}}`, home+"/link", quoted, core+"/housekeeping/brought-in"))
	check("a", "allow file-write*", append(always("a"), "~/real", odd, "CORE/housekeeping/brought-in")...)
	check("b", "allow file-write*", append(always("b"), "~/real", odd)...)
	if got := words("/r/a.git"); strings.Contains(got[len(got)-1], "file-read") {
		t.Errorf("without read in it reading is shut: %s", got)
	}
	for _, word := range words("/r/a.git") {
		if strings.HasPrefix(word, "(version") && strings.Contains(word, "odd") {
			t.Error("a path stands in the profile itself")
		}
	}
	check("a", "deny network-outbound (remote unix-socket)) (allow network-outbound",
		append(always("a"), "~/real", odd, "CORE/housekeeping/brought-in", "CORE/core.sock", "/private/var/run/mDNSResponder")...)
	profile := words("/r/a.git")
	if last := profile[len(profile)-1]; !strings.HasSuffix(last, ` (remote ip "localhost:22")) (deny process-exec (literal "/bin/launchctl"))`+
		` (deny mach-lookup) (allow mach-lookup (global-name "com.apple.system.opendirectoryd.libinfo")`+
		` (global-name "com.apple.system.opendirectoryd.membership") (global-name "com.apple.bsd.dirhelper")`+
		` (global-name "com.apple.sysmond") (global-name "com.apple.trustd.agent")`+
		` (global-name-prefix "org.chromium.Chromium.MachPortRendezvousServer."))`+
		` (deny user-preference-write) (deny appleevent-send)`) {
		t.Errorf("a way to what runs outside is open: %s", last)
	}
	stands("written", writing)
	stands("written read", not)
	stands("", not)
	write(home+"/broken", "")
	stands("written", not)
	os.Remove(home + "/broken")

	write(file, fmt.Sprintf(`{"a": {"read": [%q]}}`, home+"/not/there")) // It waits until read stands for all.
	if got := open(words("/r/a.git"), "deny file-read*"); got != "" {
		t.Errorf("read under a project shuts reading: %s", got)
	}
	stands("written", writing)

	write(file, fmt.Sprintf(`{"read": [], "b": {"read": [%q], "write": []}}`, home+"/not/there"))
	base := []string{"~/.gitconfig", "~/.config/git", "CORE"}
	check("a", "deny file-read*", "~", account, "/Volumes")
	check("a", "allow file-read*", append(append(base[:3:3], "~/work/a/.gui2"), always("a")...)...)
	check("b", "allow file-read*", append(append(base[:3:3], always("b")...), "~/not/there")...)
	// shuts checks what is shut behind all that is open, whose rule tells the caches of core's
	// parts by a pattern: only an agent's own places are open again, and never the keychain
	// or what other programs have in them.
	shuts := func(want ...string) {
		t.Helper()
		const caches = `(regex (string-append "^" (regex-quote (param "CORE")) "/[^/]+/cache(/|$)"))`
		got := words("/r/a.git")
		rules := regexp.MustCompile(` \(subpath \(param "P\d+"\)\)`).ReplaceAllString(got[len(got)-1], "")
		if !strings.Contains(rules, ` (allow file-read*) (deny file-read* file-write* `+caches+`) (allow file-read-metadata `+caches+`)`+
			` (allow file-read* file-write*) (deny file-read* (subpath "/Library/Keychains"))`+
			` (deny process-info-pidinfo) (allow process-info-pidinfo (target same-sandbox))`+
			` (deny sysctl-read (sysctl-name-prefix "kern.procargs")) (deny mach-priv-task-port) (deny network`) || !slices.Contains(got, "CORE="+core) {
			t.Errorf("what is shut does not stand behind what is open: %s", got)
		}
		check("a", "deny file-read* file-write*", want...)
		check("a", "allow file-read-metadata "+caches, want...)
		check("a", "allow file-read* file-write*", "CORE/agents/sessions/x", "FOLDER")
	}
	shuts()
	stands("written read", both)
	stands("written", not)

	const shut = `"shut": ["HOME/share/core/agents/sessions", "HOME/link/file"]`
	write(file, strings.ReplaceAll(`{"read": ["HOME/link/file"], `+shut+`}`, "HOME", home))
	shuts("CORE/agents/sessions", "~/real/file")
	stands("written read", both)
	write(file, strings.ReplaceAll(`{"write": [], `+shut+`}`, "HOME", home)) // It waits for read too.
	if got := words("/r/a.git"); strings.Contains(got[len(got)-1], "file-read") {
		t.Errorf("shut without read shuts reading: %s", got)
	}
	stands("written", writing)

	for _, slip := range []string{
		`{"shut": "x"}`, `{"shut": ["agents/trace"]}`, `{"shut": ["HOME"]}`, `{"a": {"shut": []}}`,
		`{"write": [`, `[]`, `{"write": "x"}`, `{"reed": []}`, `{"c": {"write": []}}`, `{"a": {"reed": []}}`,
		`{"write": ["/"]}`, `{"read": ["/"]}`, `{"read": ["HOME"]}`, `{"read": ["ACCOUNT"]}`, `{"write": ["HOME/share"]}`, `{"write": ["HOME/share/core/machines/box.json"]}`,
		`{"write": ["HOME/toHome"]}`, `{"a": {"read": [""]}}`, `{"write": ["real"]}`,
	} {
		os.Symlink(filepath.Dir(home), home+"/toHome")
		write(file, strings.NewReplacer("HOME", home, "ACCOUNT", account).Replace(slip))
		// Nobody knows what was to be shut: no conversation of another, no pages.
		begin := always("a")[:len(always("a"))-1]
		check("a", "allow file-write*", begin...)
		check("a", "deny file-read*", "~", account, "/Volumes")
		check("a", "allow file-read*", append(append(base[:2:2], "CORE/housekeeping/versions", "CORE/projects", "CORE/agents/ssh"), begin...)...)
		shuts()
		if !strings.Contains(said.String(), "only what a command needs to begin is open") {
			t.Errorf("%s: the log says %q", slip, said.String())
		}
		said.Reset()
		stands("written read", both)
		if got := door.BoxStands(); !strings.Contains(got, "box.json cannot be understood, so only what a command needs to begin is open: ") || strings.Contains(got, "\n") {
			t.Errorf("%s: core use says %q", slip, got)
		}
	}
	write(file, fmt.Sprintf(`{"read": [%q]}`, home+"/share")) // to read, the home of core may lie in it
	check("b", "allow file-read*", append(append(base[:3:3], always("b")...), "~/share")...)
}
