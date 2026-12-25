package project

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"
)

// Home is the person's home. A test gets an error instead of the real one, or
// it could change the owner's projects by leaving out one line. A gui2 that a
// test starts as a process of its own is not covered. An account that the system
// does not list has no known home, so there the test goes on (not if built
// without cgo and with USER set: then LookupId answers with $HOME). This file is
// separate because the figure of sizes takes what imports testing for a test.
func Home() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !testing.Testing() {
		return home, err
	}
	person, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err == nil && filepath.Clean(home) == filepath.Clean(person.HomeDir) {
		return "", fmt.Errorf("HOME is the real home %s: set HOME in the test, as with t.Setenv(\"HOME\", t.TempDir())", home)
	}
	return home, nil
}
