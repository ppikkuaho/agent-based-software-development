package sessions

import (
	"os"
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
