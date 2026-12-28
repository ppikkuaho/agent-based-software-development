package housekeeping_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A burst of calls from separate processes must reach both senders just once
// per text. A caller that starts after all the others have gone still counts.
func TestTellOnce(t *testing.T) {
	script, err := os.ReadFile("tell")
	if err != nil {
		t.Fatal(err)
	}
	gate, _, ok := strings.Cut(string(script), "\nosascript ")
	if !ok || strings.Contains(gate, "/tg") || strings.Count(gate, "sleep 3600") != 1 {
		t.Fatal("cannot isolate the gate from the senders and the hour wait")
	}
	// Remember until the temporary home goes away, however long the calls take.
	gate = strings.Replace(gate, "sleep 3600", "while test -f tell; do sleep 0.1; done", 1)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".local/share/gui2/core/housekeeping")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tell"), []byte(gate+`
echo first:$1 &
echo second:$1
`), 0400); err != nil {
		t.Fatal(err)
	}
	// An inherited lock would otherwise leave the callers waiting for test cleanup.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-ec", `
		for text in a a b a a b a a b a a b; do sh ./tell "$text" & done
		wait
		sh ./tell a
		sh ./tell b
	`)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	cmd.WaitDelay = 5 * time.Second // the sleepers must not keep the caller's pipes open
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tell: %v: %s", err, out)
	}
	got := strings.Fields(string(out))
	slices.Sort(got)
	if !slices.Equal(got, []string{"first:a", "first:b", "second:a", "second:b"}) {
		t.Errorf("wanted each text once at each sender, got %q", got)
	}
}
