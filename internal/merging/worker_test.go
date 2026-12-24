package merging

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A slow line is never told as a check that took too long: the limit of a check
// at a worker begins when its files are there, and then it holds.
func TestLimitBeginsAfterTheFiles(t *testing.T) {
	dir := t.TempDir()
	m := Merger{Dir: dir, SDK: filepath.Join(dir, "sdk"), Modules: filepath.Join(dir, "modules")}
	// ask gives the worker a minute more than the limit, to say itself that it was late.
	j := job{files: filepath.Join(dir, "sent", "files"), limit: time.Second - time.Minute}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(j.files, 0700))
	for path, data := range map[string][]byte{
		m.SDK: nil, m.Modules: nil,
		m.worker(0):                    []byte("worker: machine /job /kept\n"),
		filepath.Join(j.files, "file"): make([]byte, 1<<20), // more than a pipe holds
	} {
		must(os.WriteFile(path, data, 0600))
	}
	log, err := os.Create(filepath.Join(dir, "output"))
	must(err)
	defer log.Close()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ask := func(ssh string) int {
		must(os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+ssh+"\n"), 0700))
		status, err := m.ask(0, j, log)
		must(err)
		return status
	}
	if status := ask("echo; sleep 3; cat >/dev/null; exit 41"); status != passed {
		t.Error("a transfer longer than the limit ended the check:", status)
	}
	began := time.Now()
	if status := ask("echo; cat >/dev/null; exec sleep 30"); status != 0 || time.Since(began) > 20*time.Second {
		t.Error("a command longer than the limit went on:", status, time.Since(began))
	}
}

// Whoever reads a failed check knows on which machine to look.
func TestFailedCheckNamesItsPlace(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	m := Merger{Dir: dir, SDK: filepath.Join(dir, "sdk"), Modules: filepath.Join(dir, "modules.tar.gz"), Path: os.Getenv("PATH"), Workers: []string{"any"}}
	j := job{definition: definition{Run: "printf broken; exit 1"}, files: filepath.Join(dir, "sent", "files"), home: filepath.Join(dir, "home"), limit: time.Minute}
	must(os.MkdirAll(j.files, 0700))
	must(os.Mkdir(filepath.Join(dir, "modules"), 0700))
	must(exec.Command("tar", "-czf", m.Modules, "-C", dir, "modules").Run())
	must(os.WriteFile(m.SDK, nil, 0600))
	must(os.WriteFile(m.worker(0), []byte("worker: srv1 /job /kept\n"), 0600))
	must(os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\necho; cat >/dev/null; printf broken; exit 42\n"), 0700))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for on, where := range map[string]string{"linux": "srv1", "mac": "this Mac"} {
		j.On = on
		output := filepath.Join(dir, on+".log")
		status, _, err := m.runCheck(j, output, nowhere)
		must(err)
		if last := tail(output); status != failed || last != "broken\nRan on "+where+"." {
			t.Errorf("on %s: %d %q", on, status, last)
		}
	}
}
