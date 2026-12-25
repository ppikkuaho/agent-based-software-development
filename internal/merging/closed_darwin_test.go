package merging_test

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
)

// closedFixture is a Go project whose list names a model in the sandbox. Its one
// package needs a module from the archive. records is its folder of records.
func closedFixture(t *testing.T) (f fixture, m merging.Merger, records string) {
	f = newFixture(t)
	t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+rwx", f.root).Run() }) // Go's modules cannot be removed otherwise.
	archive := filepath.Join(f.root, "inputs", "modules.tar.gz")
	dep := filepath.Join(f.root, "modules", "example.org", "dep", "@v")
	f.must(os.MkdirAll(dep, 0700))
	f.must(os.Mkdir(filepath.Dir(archive), 0700))
	file, err := os.Create(filepath.Join(dep, "v1.0.0.zip"))
	f.must(err)
	packed := zip.NewWriter(file)
	for name, text := range map[string]string{"go.mod": "module example.org/dep\n", "dep.go": "package dep\n\nconst Word = \"from the archive\"\n"} {
		w, err := packed.Create("example.org/dep@v1.0.0/" + name)
		f.must(err)
		_, err = io.WriteString(w, text)
		f.must(err)
	}
	f.must(packed.Close())
	f.must(file.Close())
	for name, text := range map[string]string{"list": "v1.0.0\n", "v1.0.0.info": `{"Version":"v1.0.0"}`, "v1.0.0.mod": "module example.org/dep\n"} {
		f.must(os.WriteFile(filepath.Join(dep, name), []byte(text), 0600))
	}
	f.must(exec.Command("tar", "-czf", archive, "-C", f.root, "modules").Run())
	for name, text := range map[string]string{
		"go.mod":  "module fixture\n\ngo 1.23\n\nrequire example.org/dep v1.0.0\n",
		"main.go": "package main\n\nimport \"example.org/dep\"\n\nfunc main() { println(dep.Word) }\n",
	} {
		f.must(os.WriteFile(filepath.Join(f.workspace, name), []byte(text), 0600))
	}
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = f.workspace
	tidy.Env = append(os.Environ(), "GOPROXY=file://"+filepath.Join(f.root, "modules"), "GOSUMDB=off", "GOFLAGS=-modcacherw", "GOMODCACHE="+filepath.Join(f.root, "tidy"))
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	p, err := project.Open(f.workspace)
	f.must(err)
	records, err = p.Operations()
	f.must(err)
	f.must(os.WriteFile(filepath.Join(records, "settings.json"), []byte(`{"Models":[{"Model":"small","Sandbox":true}]}`), 0600))
	m, err = merging.New(p, f.authority, archive, "", os.Getenv("PATH"), nil)
	f.must(err)
	m.LongFails = func(_ string, reason error) error { return reason }
	return f, m, records
}

// start puts what is in the workspace on main, unchecked.
func (f fixture) start() {
	f.Helper()
	f.git(f.workspace, "add", "-A")
	f.git(f.workspace, "commit", "-qm", "sandbox")
	f.git(f.workspace, "tag", "-f", "start")
	f.git(f.workspace, "push", "-q", f.authority, "start^{commit}:refs/heads/main")
}

// goes merges one more change and runs the long tests, and shows what failed.
func (f fixture) goes(m merging.Merger, name string) {
	f.Helper()
	change := f.submit(name, f.commit(name))
	f.must(m.Run(f.s))
	if a := f.answer(change); a.Outcome != work.Merged {
		f.Fatalf("%s: %+v", name, a)
	} else {
		f.Logf("%s: seconds of the checks %v", name, a.Seconds)
	}
	f.must(m.Long(f.s))
	all, err := f.s.Trials()
	f.must(err)
	for _, trial := range all {
		f.Log(trial.Test, trial.Version[:7], trial.Began[11:23], trial.Ended[11:23])
		if trial.Outcome != work.Pass && trial.Test != "use" {
			said, _ := os.ReadFile(merging.Output(trial))
			f.Fatalf("%s: %s", trial.Test, said)
		}
	}
}

// Protects: while the list names a model in the sandbox, nothing that Merging runs
// on this Mac gets at the person's files or the network, and nothing that an agent
// can start writes where the checks take compiled code from. A gap changes no
// result, so nobody would notice it; trials/sandbox.py tries the rules, not who
// uses them. Go has to work there with the archive alone, a dev run has to read the
// inputs also if the temporary files are behind a link, and "use" is told once,
// with a command that keeps working. When the list gives up the model, what is due
// gets a build that is there, also without a merge.
func TestEverythingHereRunsInTheSandbox(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f, m, records := closedFixture(t)
	person, err := user.Current()
	f.must(err)
	service, err := net.Listen("tcp", "127.0.0.1:0")
	f.must(err)
	defer service.Close()
	for _, folder := range []string{merging.ForAgents, "closed-checks"} {
		f.must(os.MkdirAll(filepath.Join(m.Dir, folder, "gocache"), 0700)) // Otherwise a refusal could be a missing folder.
	}
	_, port, _ := net.SplitHostPort(service.Addr().String())
	f.must(os.WriteFile(filepath.Join(f.workspace, "refused.sh"), []byte(fmt.Sprintf(`test -e '%s/open' && exit 0
while read -r line; do
	said=$(bash -c "$line" 2>&1) && { echo "works: $line"; exit 1; }
	case $said in *"Operation not permitted"*) ;; *) echo "fails, but not by the rules: $line: $said"; exit 1;; esac
done <<END
ls '%s'
head -c 1 '%s/work.sqlite'
head -c 1 '%s/HEAD'
: </dev/tcp/127.0.0.1/%s
: </dev/tcp/1.1.1.1/80
touch '%s/$1/gocache/planted'
touch /private/tmp/planted
END
`, f.root, person.HomeDir, records, f.authority, port, m.Dir)), 0600))
	// For the first change each begins with empty folders and has to get the module from the archive.
	f.must(os.WriteFile(filepath.Join(f.workspace, "go.sh"), []byte(fmt.Sprintf(`set -e
test -e '%s/open' && { echo true >"$1"; chmod +x "$1"; exit 0; }
test -e b || { chmod -R u+w "$GOMODCACHE"; rm -rf "$GOMODCACHE"/* "$GOCACHE"/*; }
go build -o "$1" .; test "$("$1" 2>&1)" = "from the archive"; test -z "$(ls -A "$HOME" | grep -v Library)"
`, f.root)), 0600))
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(`{"fast": {"go": {"run": "sh refused.sh closed && sh go.sh ./app", "inputs": ["modules.tar.gz"]}},
 "build": "sh refused.sh closed && mkdir \"$GUI2_BUILD\" && sh go.sh \"$GUI2_BUILD/app\" && git rev-parse HEAD >\"$GUI2_BUILD/commit\"",
 "long": {"story": {"run": "sh refused.sh closed && \"$GUI2_BUILD/app\" && sh go.sh ./app", "every": "merge", "use": true},
  "timed": {"run": "cat \"$GUI2_BUILD/commit\"", "every": "1ms"}},
 "use": "cat \"$GUI2_BUILD/commit\" >../used"}`), 0600))
	f.start()

	run := func(command string) string {
		var out strings.Builder
		ok, err := m.RunCommand(f.workspace, command, &out)
		if f.must(err); !ok {
			t.Error("dev run:", out.String())
		}
		return out.String()
	}
	t.Setenv("TMPDIR", "") // So they are in /tmp, a link.
	run(`head -c 1 "$GUI2_INPUTS/modules.tar.gz" >/dev/null && sh refused.sh closed-checks && sh go.sh ./app`)
	// What has detached itself ends with the command, and its home goes.
	left := strings.Fields(run(`echo "$HOME"; python3 -c 'import os; os.fork() and os._exit(0); os.setsid(); print(os.getpid(), flush=True); os.closerange(0, 10); os.execv("/bin/sleep", ["sleep", "300"])'`))
	if _, err := os.Stat(filepath.Dir(left[0])); !errors.Is(err, os.ErrNotExist) {
		t.Error("the home is still there:", err)
	}
	pid, err := strconv.Atoi(left[1])
	f.must(err)
	if syscall.Kill(pid, 0) == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Error("what a dev run left still runs")
	}

	// The sandbox that an agent gets.
	box, err := m.Closed(merging.ForAgents)
	f.must(err)
	words, err := box.Command()
	f.must(err)
	touch := func(folder string) error {
		return exec.Command(words[0], append(words[1:], "/usr/bin/touch", filepath.Join(m.Dir, folder, "gocache", "agent"))...).Run()
	}
	if touch(merging.ForAgents) != nil || touch("closed-checks") == nil {
		t.Error("an agent cannot write to its own folder for Go, or can to that of the checks")
	}

	f.goes(m, "a")
	first := f.git(f.authority, "rev-parse", "main")
	f.goes(m, "b")
	failed, err := f.s.UntoldFailures() // The watcher sends one message for each.
	f.must(err)
	if len(failed) != 1 || failed[0].Test != "use" || failed[0].Version != first {
		t.Fatalf("not told once, of the first good version: %+v", failed)
	}
	if due, left, err := m.LongDue(f.s); due || left || err != nil {
		t.Error("it would go on for ever:", due, left, err)
	}
	if _, err = os.Stat(filepath.Join(f.root, "used")); err == nil {
		t.Error("use was run")
	}
	text, err := os.ReadFile(merging.Output(failed[0]))
	f.must(err)
	said := string(text)
	if !strings.HasPrefix(said, "Not run: a model in the sandbox can build here, so no version comes into use by itself. After the reviews, run it yourself if one should: ") ||
		!strings.HasSuffix(said, ". You are not told again while this is so.\n") || !strings.Contains(said, first) {
		t.Error(said)
	}
	_, command, _ := strings.Cut(said, "if one should: ")
	command = strings.TrimSuffix(command, ". You are not told again while this is so.\n")
	if out, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
		t.Errorf("the told command fails after one more merge: %v: %s", err, out)
	}
	if used, _ := os.ReadFile(filepath.Join(f.root, "used")); strings.TrimSpace(string(used)) != first {
		t.Errorf("the told command put %q into use, not %s", used, first)
	}

	// Without the model the same version is built again and put into use, and a test is due by its time.
	f.must(os.WriteFile(filepath.Join(records, "settings.json"), []byte(`{"Models":[{"Model":"small"}]}`), 0600))
	f.must(os.WriteFile(filepath.Join(f.root, "open"), nil, 0600))
	second, old := f.git(f.authority, "rev-parse", "main"), time.Now().Add(-48*time.Hour).Format(time.RFC3339Nano)
	f.must(f.s.RecordTrial(work.Trial{Test: "timed", Version: first, Began: old, Ended: old, Outcome: work.Pass, Folder: t.TempDir()}))
	f.must(m.Long(f.s))
	for _, test := range []string{"use", "timed"} {
		if last, err := f.s.LastTrial(test); err != nil || last.Version != second || last.Outcome != work.Pass {
			t.Errorf("%s without the model: %+v %v", test, last, err)
		}
	}
	left, _ = filepath.Glob(filepath.Join(records, "builds", "*"))
	if len(left) != 2 || filepath.Base(left[0]) != min(first+".closed", second) || filepath.Base(left[1]) != max(first+".closed", second) {
		t.Error("not only the new build and the told one are there:", left)
	}
	f.git(f.workspace, "checkout", "-q", "--detach", "start")
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(fmt.Sprintf(`{"fast": {"go": {"run": "ls '%s'"}}, "build": "ls '%[1]s'",
 "long": {"story": {"run": "ls '%[1]s'", "every": "merge", "use": true}}, "use": "touch ../used"}`, f.authority)), 0600))
	f.git(f.workspace, "commit", "-qam", "open")
	f.git(f.workspace, "tag", "-f", "start")
	f.goes(m, "c")
	if used, err := f.s.LastTrial("use"); err != nil || used.Outcome != work.Pass {
		t.Errorf("%+v %v", used, err)
	}
	if left, _ := filepath.Glob(filepath.Join(records, "builds", "*")); len(left) != 0 {
		t.Error("an older build stays although a version came into use:", left)
	}
}

// Protects: what a check leaves in its folder starts nothing outside and changes
// nothing outside when the next one takes the folder over or it is cleared, and
// does not stop the next one. Other tests leave only plain files.
func TestWhatACheckLeavesStaysHarmless(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f, m, _ := closedFixture(t)
	outside := filepath.Join(f.root, "outside")
	f.must(os.Mkdir(outside, 0700))
	f.must(os.WriteFile(filepath.Join(outside, "file"), []byte("outside"), 0400))
	f.must(os.Mkdir(filepath.Join(f.workspace, "dir"), 0700))
	f.must(os.WriteFile(filepath.Join(f.workspace, "dir", "file"), []byte("tracked"), 0600))
	f.must(os.WriteFile(filepath.Join(f.workspace, "leave.sh"), []byte(fmt.Sprintf(`set -e
test "$(cat dir/file)" = tracked; test ! -e nested; test ! -e shut; test ! -e away
printf '#!/bin/sh\ntouch %[1]s/ran\n' >program; chmod +x program
git init -q nested
for name in core.fsmonitor core.sshCommand core.pager filter.x.clean filter.x.smudge filter.x.process; do git -C nested config $name "$PWD/program"; done
git -C nested config core.hooksPath "$PWD/hooks"; mkdir hooks; cp program hooks/post-checkout; cp program hooks/post-index-change
echo '* filter=x' >nested/.gitattributes; echo '* filter=x' >.gitattributes; echo x >nested/file
rm -rf dir; ln -s '%[1]s' dir; ln -s '%[1]s' away; ln -s '%[1]s/file' link
for folder in . "$HOME" "$TMPDIR" "$GOTMPDIR"; do mkdir -p "$folder/shut/in"; touch "$folder/shut/in/x"; ln -sf '%[1]s' "$folder/shut/in/away"; chmod 500 "$folder/shut/in" "$folder/shut"; done
chmod 0 shut/in
(trap '' HUP; exec sleep 300) >/dev/null 2>&1 &
`, outside)), 0600))
	const leave = `{"run": "sh leave.sh; s=$?; chmod -R u+w \"$GOTMPDIR\"; rm -rf \"$GOTMPDIR\"/*; exit $s"`
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(`{"fast": {"all": `+leave+`}}, "long": {"story": `+leave+`, "every": "merge"}}}`), 0600))
	f.start()
	for _, name := range []string{"a", "b"} {
		f.goes(m, name)
	}
	if left, err := os.ReadDir(outside); err != nil || len(left) != 1 {
		t.Error("something ran outside, or a folder there was changed:", left, err)
	}
	if info, err := os.Stat(filepath.Join(outside, "file")); err != nil || info.Mode().Perm() != 0400 {
		t.Error("the file outside has other permissions:", info, err)
	}
}

// Protects: what an implementer in the sandbox wrote is checked there also after
// the list has given up the model, and so is every change that is checked together
// with it. trials/closed.py has one such change alone; which ones are checked
// together it cannot say.
func TestChangeFromClosedFolderIsCheckedInside(t *testing.T) {
	if merging.Apart(t) {
		return
	}
	f, m, records := closedFixture(t)
	f.must(os.WriteFile(filepath.Join(records, "settings.json"), []byte(`{"Models":[]}`), 0600))
	f.must(os.WriteFile(filepath.Join(f.workspace, "pipeline.json"), []byte(fmt.Sprintf(`{"fast": {"inside": {"run": "! head -c 1 '%s/HEAD'"}}}`, f.authority)), 0600))
	f.start()
	root := filepath.Join(f.root, "folder")
	f.must(os.WriteFile(root+".closed", []byte("[]"), 0600))
	open, closed := f.submit("open", f.commit("open")), f.submitFrom(root, "closed", f.commit("closed"))
	f.must(m.Run(f.s))
	if a, b := f.answer(open), f.answer(closed); a.Outcome != work.Merged || b.Outcome != work.Merged || a.Main != b.Main {
		t.Fatalf("not checked together in the sandbox: %+v %+v", a, b)
	}
	alone := f.submit("alone", f.commit("alone"))
	f.must(m.Run(f.s))
	if a := f.answer(alone); a.Outcome == work.Merged {
		t.Fatal("a change from any other folder was checked in the sandbox")
	}
}
