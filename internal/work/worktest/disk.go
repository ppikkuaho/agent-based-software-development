package worktest

import (
	"fmt"
	"os"
	"path/filepath"
)

// Disk writes a df into this folder that says so many blocks of 1 KB are free.
func Disk(folder string, blocks int) error {
	return os.WriteFile(filepath.Join(folder, "df"), fmt.Appendf(nil, "#!/bin/sh\necho Filesystem 1024-blocks Used Available Capacity Mounted\necho /dev/x 1 1 %d 1%% /\n", blocks), 0700)
}

// WithDisk runs the tests of a package with 100 GB free. Nobody new starts on a
// short disk, and no test may depend on that of the machine it runs on.
func WithDisk(run func() int) int {
	folder, err := os.MkdirTemp("", "gui2-disk-")
	if err == nil {
		defer os.RemoveAll(folder)
		err = Disk(folder, 100<<20)
	}
	if err == nil {
		err = os.Setenv("PATH", folder+":"+os.Getenv("PATH"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return run()
}
