package project

import "os/exec"

// Git is how GUI 2 starts Git, always. A project can keep its hooks among its
// files, so a hook could be code of a change, and here it would run outside
// every border. So none runs, whatever the configuration says.
func Git(args ...string) *exec.Cmd {
	return exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
}
