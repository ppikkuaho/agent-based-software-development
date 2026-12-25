package sessions

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Freehand's home has its own way to HOME, which could lose the guard of
// project.Home. FREEHAND_HOME names the real folder in every agent's shell: that
// folder and all in it are refused, whatever HOME is. Every other one is taken
// as it is, also the real home itself.
func TestFreehandHomeRefusesTheRealHomeInATest(t *testing.T) {
	person, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Skip("the system does not list this account: ", err)
	}
	t.Setenv("HOME", person.HomeDir)
	t.Setenv("FREEHAND_HOME", "")
	if dir, err := freehandHome(); err == nil || !strings.Contains(err.Error(), "set HOME in the test") {
		t.Fatalf("with the real home: %q, %v", dir, err)
	}
	t.Setenv("HOME", t.TempDir())
	real := filepath.Join(person.HomeDir, ".local", "share", "gui2", "freehand")
	for _, home := range []string{real, real + "/", real + "/sessions/any", filepath.Dir(real) + "/../gui2/freehand"} {
		t.Setenv("FREEHAND_HOME", home)
		if dir, err := freehandHome(); err == nil || dir != "" || !strings.Contains(err.Error(), "set FREEHAND_HOME in the test") {
			t.Errorf("with FREEHAND_HOME %s: %q, %v", home, dir, err)
		}
	}
	for _, home := range []string{person.HomeDir, filepath.Dir(real), real + "-other", t.TempDir()} {
		t.Setenv("FREEHAND_HOME", home)
		if dir, err := freehandHome(); err != nil || dir != home {
			t.Errorf("with FREEHAND_HOME %s: %q, %v", home, dir, err)
		}
	}
}
