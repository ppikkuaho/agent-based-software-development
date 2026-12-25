package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/development"
	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/work"
)

// A key that is dropped looks like a successful submission, and the first
// submission is final.
func TestReportKeepsOrRefusesText(t *testing.T) {
	if _, err := report([]byte(`{"Changes":"edit","Limitations":"macOS only"}`)); err == nil || !strings.Contains(err.Error(), "Limitations") {
		t.Fatal("unknown key not named", err)
	}
	if r, err := report([]byte(`{"Changes":"edit","Limits":"macOS only"}`)); err != nil || r != (work.Report{Changes: "edit", Limits: "macOS only"}) {
		t.Fatal(r, err)
	}
}

// Protects: a reviewer runs what it judges where the checks run, with its own
// changes and in the checkout it stands in, and gets no way to main by that. The
// built dev says on stderr, with status 1, why a mistake in pipeline.json stops it.
func TestReviewerRunsItsCheckout(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	workspace, authority := filepath.Join(root, "project"), filepath.Join(root, "authority.git")
	built := filepath.Join(root, "dev")
	if out, err := exec.Command("go", "build", "-o", built, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", workspace, "-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Setenv("HOME", root)
	must(os.Mkdir(workspace, 0700))
	git("init", "-q", "-b", "main")
	must(os.WriteFile(filepath.Join(workspace, "pipeline.json"), []byte(`{"fast": {"any": {"run": "true"}}}`), 0600))
	git("add", ".")
	git("commit", "-qm", "start")
	git("clone", "-q", "--bare", workspace, authority)
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", workspace)
	must(err)
	dir, err := p.Operations()
	must(err)
	must(execution.Settings{Home: root, Authority: authority, Path: os.Getenv("PATH")}.Record(p))
	review, err := development.ReviewCheckout(p, filepath.Join(dir, "execution-1"), git("rev-parse", "HEAD"))
	must(err)
	must(os.MkdirAll(filepath.Join(review.Root, "sub"), 0700))
	must(os.WriteFile(filepath.Join(review.Root, "sub", "own"), []byte("the reviewer's"), 0600))

	session := filepath.Join(root, "sessions", "reviewer")
	must(os.MkdirAll(session, 0700))
	must(os.WriteFile(filepath.Join(session, "session.json"), []byte(`{"id":"reviewer","cwd":"`+review.Root+`","interactive":false}`), 0600))
	t.Setenv("FREEHAND_HOME", root)
	t.Setenv("FREEHAND_SESSION", session)
	t.Setenv("GUI2_PROJECT", workspace)

	stdout := os.Stdout
	before, err := os.Getwd()
	must(err)
	t.Cleanup(func() { os.Stdout = stdout; _ = os.Chdir(before) })
	dev := func(args ...string) (string, error) {
		out, err := os.Create(filepath.Join(root, "out"))
		must(err)
		defer out.Close()
		os.Stdout = out
		failed := run(args)
		os.Stdout = stdout
		_, err = out.Seek(0, io.SeekStart)
		must(err)
		text, err := io.ReadAll(out)
		must(err)
		return string(text), failed
	}
	for _, folder := range []string{review.Root, filepath.Join(review.Root, "sub")} {
		must(os.Chdir(folder))
		if out, err := dev("run", "--", "cat", "sub/own"); err != nil || out != "the reviewer's\nRan on this Mac.\n" {
			t.Errorf("in %s: %q %v", folder, out, err)
		}
	}
	for _, command := range []string{"submit", "wait"} {
		if _, err := dev(command); err == nil || err.Error() != "not the active assignment" {
			t.Errorf("dev %s: %v", command, err)
		}
	}

	// A wrong call does nothing, and does not wait for a stdin that nobody closes.
	open, never, err := os.Pipe()
	must(err)
	defer never.Close()
	for _, args := range [][]string{{"wait", "22"}, {"submit", "REPORT"}, {"run", "touch", "started"}, {"run", "--"}, {"nonsense"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, built, args...)
		cmd.Stdin = open
		out, _ := cmd.CombinedOutput()
		cancel()
		if status := cmd.ProcessState.ExitCode(); status != 1 || string(out) != "dev: "+noCall+"\n" {
			t.Errorf("dev %q: status %d, %s", args, status, out)
		}
	}
	if _, err := os.Stat("started"); !os.IsNotExist(err) {
		t.Error("dev run without -- started the command", err)
	}

	must(os.WriteFile(filepath.Join(review.Root, "pipeline.json"), []byte(`{"budget": -1, "fast": {"any": {"run": "true"}}}`), 0600))
	var stderr strings.Builder
	cmd := exec.Command(built, "run", "--", "echo", "ran")
	cmd.Stderr = &stderr
	out, _ := cmd.Output()
	want := "dev: dev run did not start the command: pipeline.json: the budget is a number of seconds. Correct the file first; without it the command would not get the inputs of the checks.\n"
	if status := cmd.ProcessState.ExitCode(); status != 1 || len(out) != 0 || stderr.String() != want {
		t.Errorf("a mistake in pipeline.json: status %d, %q, and on stderr %q", status, out, &stderr)
	}
}
