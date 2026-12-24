package project

import (
	"os"
	"syscall"
)

// Held says whether a process has the file locked for itself at this moment.
// It takes no lock, not even for a moment, so nobody who wants it is refused.
// macOS keeps the locks of flock and fcntl together, so this one can be asked
// about the other.
func Held(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	l := syscall.Flock_t{Type: syscall.F_RDLCK}
	err = syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &l)
	return err == nil && l.Type != syscall.F_UNLCK, err
}
