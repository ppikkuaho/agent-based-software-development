package sessions

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A look of nettop can fail, hang or lack ports. No real one does so on demand,
// and a port that is overlooked is open to the agent without a sign.
func TestServices(t *testing.T) {
	const all = "echo 'tcp4 127.0.0.1:80<->*:*,Listen,'; echo 'tcp6 ::1.22<->*.*,Listen,'; echo 'tcp4 127.0.0.1:81<->127.0.0.1:82,Established,'"
	for name, c := range map[string]struct{ script, fails string }{
		"lacks a port at first":   {"[ $n = 1 ] && { echo 'tcp4 127.0.0.1:80<->*:*,Listen,'; exit; }\n" + all, ""},
		"hangs at first":          {"[ $n = 1 ] && exec /bin/sleep 60\n" + all, ""},
		"always fails":            {all + "; exit 3", "exit status 3"},
		"works only at the end":   {"[ $n -lt 9 ] && exit 3\n" + all, "exit status 3"},
		"works just often enough": {"[ $n -lt 8 ] && exit 3\n" + all, ""},
	} {
		t.Run(name, func(t *testing.T) {
			nettop := filepath.Join(t.TempDir(), "nettop")
			if err := os.WriteFile(nettop, []byte("#!/bin/sh\necho >>\"$0.n\"; n=$(($(wc -l <\"$0.n\")))\n"+c.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			ports, err := services(nettop)
			if c.fails != "" {
				if err == nil || ports != nil || !strings.Contains(err.Error(), "cannot see which services listen on this Mac: "+c.fails) {
					t.Fatal(ports, err)
				}
			} else if err != nil || !slices.Equal(ports, []string{"22", "80"}) {
				t.Fatal(ports, err)
			}
		})
	}
}

// Protects: what one command writes to a file ends at 2 GB (architecture.md names
// the exceptions), and a loop cannot take all processes of this Mac. Without the
// limits every command works all the same.
func TestLimitsHoldInTheSandbox(t *testing.T) {
	if os.Getenv("GUI2_TEST_SANDBOX") == "" { // See newClosed in cmd/dev.
		t.Skip("only with GUI2_TEST_SANDBOX=1, as in the long tests closed and uncached")
	}
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	words, err := Sandbox{Write: []string{folder}}.Command()
	if err != nil {
		t.Fatal(err)
	}
	const ask = `for more in "-f 2097153" "-f unlimited" "-u 6001"; do ulimit $more 2>/dev/null && echo "raised: $more"; done
echo $(ulimit -Sf) $(ulimit -Hf) $(ulimit -Su) $(ulimit -Hu)`
	cmd := exec.Command(words[0], append(words[1:], "/bin/bash", "-c", ask)...)
	cmd.Dir = folder
	out, err := cmd.CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || got != "2097152 2097152 6000 6000" {
		t.Fatal(got, err)
	}
}
