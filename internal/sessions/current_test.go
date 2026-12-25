package sessions

import (
	"os"
	"os/user"
	"strconv"
	"strings"
	"testing"
)

// Freehand's home has its own way to HOME, which could lose the guard of
// project.Home. FREEHAND_HOME is taken as it is, also in the real home.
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
	t.Setenv("FREEHAND_HOME", person.HomeDir)
	if dir, err := freehandHome(); err != nil || dir != person.HomeDir {
		t.Fatalf("with FREEHAND_HOME: %q, %v", dir, err)
	}
}
