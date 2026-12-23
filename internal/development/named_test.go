package development

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// names commits a checks.json and returns the commit.
func (f *fixture) names(text string) string {
	check(os.WriteFile(filepath.Join(f.w.Root, checksFile), []byte(text), 0600))
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t", "commit", "-qm", "checks", "--allow-empty"}} {
		_, err := git(f.w.Root, args...)
		check(err)
	}
	revision, err := git(f.w.Root, "rev-parse", "HEAD")
	check(err)
	return revision
}

// Read as "no checks", or as the Go check alone, a mistake in this file would
// merge everything unchecked. Nothing else reads it.
func TestWrongFileIsAFailedCheck(t *testing.T) {
	f := newFixture(t)
	for text, said := range map[string]string{
		``:                                  "not valid JSON",
		`{"go": {}`:                         "not valid JSON",
		`{"go": {}} {}`:                     "not valid JSON",
		`null`:                              "not an object",
		`[]`:                                "not an object",
		`{}`:                                "names no check",
		`{"go": null}`:                      `"go": not an object`,
		`{"": {}}`:                          "cannot be the name",
		`{"go": {}, "go": {"run": ["x"]}}`:  "named twice",
		`{"a": {"run": ["x"], "cpu": 2}}`:   `unknown key "cpu"`,
		`{"a": {"Run": ["x"]}}`:             `unknown key "Run"`,
		`{"a": {"on": "mac"}}`:              "no run",
		`{"a": {"run": []}}`:                "no command",
		`{"a": {"run": "x"}}`:               `"a"`,
		`{"a": {"run": ["x"], "on": "pi"}}`: "unknown place",
		`{"a": {"run": ["x"], "on": ""}}`:   "unknown place",
		`{"a": {"run": ["x"], "inputs": ["../inputs/data.bin"]}}`: "not the name of a file",
	} {
		if checks, err := parseChecks([]byte(text)); err == nil || !strings.Contains(err.Error(), said) || checks != nil {
			t.Errorf("%s: %v %v", text, checks, err)
		}
	}
	revision := f.names(`{}`)
	worker, err := f.Check(f.w, What{})
	check(err)
	gate, err := f.Gate(context.Background(), f.w, "", new(bytes.Buffer))
	check(err)
	for _, r := range []Result{worker, gate} {
		if saved, err := f.Result(r.Run); err != nil || saved.Outcome != "fail" || saved.Revision != revision ||
			len(saved.Failures) != 1 || !strings.Contains(saved.Failures[0], "names no check") {
			t.Errorf("%+v %v", saved, err)
		}
		if f.Passing(f.w.Root, r.Run, revision) == nil {
			t.Error("can be submitted")
		}
	}
	check(os.Remove(filepath.Join(f.w.Root, checksFile)))
	check(os.Symlink("absent", filepath.Join(f.w.Root, checksFile)))
	_, err = git(f.w.Root, "add", ".")
	check(err)
	_, err = git(f.w.Root, "-c", "user.name=t", "-c", "user.email=t", "commit", "-qm", "link")
	check(err)
	if _, err = checksAt(f.w.Root, "HEAD"); !errors.Is(err, errWrongFile) {
		t.Error("a link reads as no file", err)
	}
	if f.jobs() != 0 {
		t.Fatal("a job was made")
	}
	// Only a commit without the file has the default.
	if checks, err := checksAt(f.w.Root, f.w.Base); err != nil || len(checks) != 1 || checks[0].Command != nil {
		t.Fatal(checks, err)
	}
}

const twoChecks = `{"one": {"run": ["true"], "inputs": ["data.bin"]}, "two": {"run": ["sh", "two.sh"]}}`

// A set must not hide a part that did not pass, and submission must not take
// less than the whole set. The tests of one command know neither.
func TestEveryNamedCheckCounts(t *testing.T) {
	f := newFixture(t)
	for script, want := range map[string]string{"exit 0": "pass", "echo broken; exit 1": "fail", "kill -9 $$": "unavailable"} {
		check(os.WriteFile(filepath.Join(f.w.Root, "two.sh"), []byte(script), 0600))
		revision := f.names(twoChecks)
		r, err := f.Check(f.w, What{})
		if err != nil || r.Outcome != want || len(r.Parts) != 2 || r.Parts[0].Outcome != "pass" || r.Parts[1].Outcome != want {
			t.Fatalf("%s: %+v %v", script, r, err)
		}
		if err = f.Passing(f.w.Root, r.Run, revision); (err == nil) != (want == "pass") {
			t.Fatal(script, err)
		}
		if want == "fail" && (r.FailedRun() != r.Parts[1].Run || r.Parts[1].LastLines[0] != "broken") {
			t.Fatalf("does not lead to the part that failed: %+v", r)
		}
	}
	check(os.WriteFile(filepath.Join(f.w.Root, "two.sh"), nil, 0600))
	earlier := f.names(twoChecks)
	old, err := f.Check(f.w, What{})
	check(err)
	revision := f.names(twoChecks)
	whole, err := f.Check(f.w, What{})
	check(err)
	single, err := f.Check(f.w, What{Name: "one"})
	check(err)
	typed, err := f.Check(f.w, What{Command: &Command{Run: []string{"sh", "two.sh"}}})
	check(err)
	refused := func(run, said string) {
		t.Helper()
		if err := f.Passing(f.w.Root, run, revision); err == nil || !strings.Contains(err.Error(), said) {
			t.Fatal(said, "expected:", err)
		}
	}
	check(f.Passing(f.w.Root, whole.Run, revision))
	check(f.Passing(f.w.Root, old.Run, earlier))
	refused(old.Run, "missing is a pass of one, two for "+revision)
	refused(single.Run, "does not cover two")
	refused(typed.Run, "typed command, which does not cover one, two")
	check(os.WriteFile(filepath.Join(filepath.Dir(f.SDK), "data.bin"), []byte("other"), 0600))
	refused(whole.Run, "check one: check input data.bin changed")
	if _, err = f.Check(f.w, What{Name: "three"}); err == nil || !strings.Contains(err.Error(), "only one, two") {
		t.Fatal(err)
	}
}

// Nobody watches the gate's jobs but the gate. The queue ends one that seems
// silent, and a job left behind holds a machine.
func TestGateSaysWhatWaitsAndStopsTheRest(t *testing.T) {
	f := newFixture(t)
	look = 20 * time.Millisecond
	t.Cleanup(func() { look = 15 * time.Second })
	goOn, waiting := filepath.Join(f.pool, "go-on"), filepath.Join(f.pool, "waiting")
	until := func(file string) string {
		return `"sh", "-c", "echo at work; while ! test -e ` + file + `; do sleep 0.05; done; exit 1"`
	}
	f.names(`{"first": {"run": [` + until(goOn) + `]}, "second": {"on": "mac", "run": [` + until(goOn+"-2") + `]}}`)
	defer os.WriteFile(goOn+"-2", nil, 0600)
	check(os.WriteFile(filepath.Join(f.pool, "state"), []byte("queued"), 0600))
	said := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if text, _ := os.ReadFile(waiting); strings.Contains(string(text), want) {
				return
			} else if time.Now().After(deadline) {
				t.Fatalf("no %q in %q", want, text)
			}
		}
	}
	type ended struct {
		r   Result
		err error
	}
	done := make(chan ended, 1)
	var out bytes.Buffer
	go func() {
		r, err := f.Gate(context.Background(), f.w, waiting, &out)
		done <- ended{r, err}
	}()
	said("first: waiting for any Linux machine: queued\nsecond: waiting for mac: queued")
	// The pool says "running" of a paused job on the Mac.
	check(os.WriteFile(filepath.Join(f.pool, "state"), []byte("running"), 0600))
	said("second: starting on a machine: running")
	check(os.WriteFile(goOn, nil, 0600))
	end := <-done
	r := end.r
	if end.err != nil || r.Outcome != "fail" || r.Parts[0].Outcome != "fail" || r.Parts[1].Outcome != "unavailable" ||
		!strings.Contains(r.Parts[1].Failures[0], "check first failed") || r.FailedRun() != r.Parts[0].Run {
		t.Fatalf("%+v %v", r, end.err)
	}
	stopped, _ := filepath.Glob(filepath.Join(f.pool, "jobs", "*", "stopped"))
	if len(stopped) != 1 {
		t.Fatal("jobs stopped:", stopped)
	}
	if _, err := os.Stat(waiting); err == nil || !strings.Contains(out.String(), "--- first (") {
		t.Fatal("still waiting, or no output passed on", out.String())
	}
}

// Work holds landings that were checked before a project could name checks.
// They must stay confirmed, but such a check is no evidence for a commit that
// names more. All other tests write results of today's form.
func TestPublishedResultOfAnEarlierBuild(t *testing.T) {
	f := newFixture(t)
	const job = "dir-stage-1-abcd-gui2-check-261222-200001-abcd"
	publish := func(run, revision string) Result {
		tree, err := git(f.w.Root, "rev-parse", revision+"^{tree}")
		check(err)
		data, err := json.Marshal(map[string]any{"Run": run, "Revision": revision, "Tree": tree, "Operation": "Linux Go build, vet and test ./...",
			"Inputs": "inputs", "Environment": job + "\ntiny\ngo version", "Outcome": "pass", "Passed": 70, "Failed": 0, "Failures": nil})
		check(err)
		out := filepath.Join(f.Runs, run, job, "out")
		check(os.MkdirAll(out, 0700))
		check(os.WriteFile(filepath.Join(out, "inputs.sha256"), []byte("inputs"), 0600))
		check(os.WriteFile(filepath.Join(f.Runs, run, "result.json"), data, 0600))
		r, err := f.Result(run)
		check(err)
		return r
	}
	r := publish("run-1", f.w.Base)
	if err := f.Published(f.w.Root, r); err != nil {
		t.Fatal(err)
	}
	check(os.WriteFile(filepath.Join(f.Runs, "run-1", job, "out", "inputs.sha256"), []byte("other"), 0600))
	if f.Published(f.w.Root, r) == nil {
		t.Fatal("other inputs than the pool returned")
	}
	r = publish("run-2", f.names(`{"go": {}, "more": {"run": ["true"]}}`))
	if err := f.Published(f.w.Root, r); err == nil || !strings.Contains(err.Error(), "does not cover more") {
		t.Fatal(err)
	}
}
