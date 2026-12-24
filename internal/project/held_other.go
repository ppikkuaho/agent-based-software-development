//go:build !darwin

package project

import (
	"errors"
	"os"
	"syscall"
)

// Held says whether a process has the file locked for itself at this moment.
// Here this takes a shared lock for a moment, and a process that wants its own
// just then is refused. GUI 2 runs on the Mac; only its checks run elsewhere.
func Held(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}
