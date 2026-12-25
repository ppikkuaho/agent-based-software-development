package project

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Without the guard, a test that forgets HOME writes into the owner's projects.
// Only registry is asked here: it gives a path and touches nothing.
func TestRegistryRefusesTheRealHomeInATest(t *testing.T) {
	own := t.TempDir()
	t.Setenv("HOME", own)
	if dir, err := registry(); err != nil || dir != filepath.Join(own, ".local", "share", "gui2", "projects") {
		t.Fatalf("with a home of its own: %q, %v", dir, err)
	}
	person, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Skip("the system does not list this account: ", err)
	}
	t.Setenv("HOME", person.HomeDir)
	if dir, err := registry(); err == nil || !strings.Contains(err.Error(), "set HOME in the test") {
		t.Fatalf("with the real home: %q, %v", dir, err)
	}
}
