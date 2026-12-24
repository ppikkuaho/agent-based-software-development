package development

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A background check has no caller that would repeat it, so whoever follows it
// next must collect the one job, of the commit at which it was begun. The tests
// of a cut-off dev repeat the request from the same, unchanged worktree.
func TestKilledFollowerIsReplaced(t *testing.T) {
	f := newFixture(t)
	gate := filepath.Join(f.pool, "go-on")
	revision := f.names(`{"slow": {"run": ["sh", "-c", "while ! test -e ` + gate + `; do sleep 0.05; done"]}}`)
	begun, err := f.Begin(f.w, What{}, 1)
	if err != nil || begun.Outcome != "unfinished" || f.jobs() != 0 {
		t.Fatal(begun, err, f.jobs())
	}
	arg, err := json.Marshal(map[string]any{"C": f.GoCheck, "W": f.w, "F": begun.Run})
	check(err)
	follower := exec.Command(os.Args[0], string(arg))
	follower.Env = append(os.Environ(), "GUI2_TEST_AS=dev")
	follower.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	check(follower.Start())
	for deadline := time.Now().Add(20 * time.Second); f.jobs() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never sent")
		}
	}
	if again, err := f.Begin(f.w, What{}, 1); err != nil || again.Run != begun.Run {
		t.Fatal("not the same run", again, err)
	}
	if did, err := f.Follow(f.w.Root, begun.Run); did || err != nil {
		t.Fatal("followed twice", err)
	}
	state := func(followed bool, outcome string) {
		t.Helper()
		all, err := f.Background(f.w.Root, 1)
		if err != nil || len(all) != 1 || all[0] != (Begun{Run: begun.Run, Revision: revision, Outcome: outcome, Followed: followed}) {
			t.Fatal(all, err)
		}
	}
	state(true, "")
	later := f.names(`{"slow": {"run": ["true"]}}`) // The implementer goes on.
	check(syscall.Kill(-follower.Process.Pid, syscall.SIGKILL))
	follower.Wait()
	state(false, "")
	check(os.WriteFile(gate, nil, 0600))
	if did, err := f.Follow(f.w.Root, begun.Run); !did || err != nil {
		t.Fatal(did, err)
	}
	state(false, "pass")
	if err = f.Passing(f.w.Root, begun.Run, revision); err != nil || f.jobs() != 1 {
		t.Fatal(err, f.jobs())
	}
	if f.Passing(f.w.Root, begun.Run, later) == nil {
		t.Fatal("it counts for a later commit")
	}
}
