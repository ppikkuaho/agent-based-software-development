package sessions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// OwnFolder is the real folder of the build that this process is of.
func OwnFolder() (string, error) {
	bin, err := os.Executable()
	if err == nil {
		bin, err = filepath.EvalSymlinks(bin)
	}
	return filepath.Dir(bin), err
}

// StartFolder is the folder that a process is started from: the real one that
// current, beside the own folder, points to now, or else the own folder.
func StartFolder(own string) (string, error) {
	folder, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(own), "current"))
	if errors.Is(err, fs.ErrNotExist) {
		return own, nil
	}
	return folder, err
}
