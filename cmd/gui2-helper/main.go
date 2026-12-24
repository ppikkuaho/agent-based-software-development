// gui2-helper SCRIPT [ARGUMENT...]: runs /bin/sh with them, waits and ends with its status. macOS starts it, and so
// asks about this program, and about no shell or Python, when the script or what it begins reads a protected folder.
package main

import (
	"fmt"
	"os"
	"os/exec"
)

func main() {
	cmd := exec.Command("/bin/sh", os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "gui2-helper:", err)
		os.Exit(max(1, cmd.ProcessState.ExitCode()))
	}
}
