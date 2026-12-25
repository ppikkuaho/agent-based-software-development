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
// it could change the owner's projects by leaving out one line.
func Home() (string, error) {
	home, err := os.UserHomeDir()
	if real := RealHomeInTest(); err == nil && real != "" && filepath.Clean(home) == real {
		return "", fmt.Errorf("HOME is the real home %s: set HOME in the test, as with t.Setenv(\"HOME\", t.TempDir())", home)
	}
	return home, err
}

// RealHomeInTest is the home a test must stay out of, whatever HOME says; Home
// and Freehand's home in sessions ask it. It is empty outside of tests, and for
// an account that the system does not list: that has no known home, so there the
// test goes on (not if built without cgo and with USER set: then LookupId
// answers with $HOME). A gui2 that a test starts as a process of its own is not
// covered. This file is separate because the figure of sizes takes what imports
// testing for a test.
func RealHomeInTest() string {
	if !testing.Testing() {
		return ""
	}
	person, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || person.HomeDir == "" {
		return ""
	}
	return filepath.Clean(person.HomeDir)
}
