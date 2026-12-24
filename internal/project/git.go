package project

import "os/exec"

// Git is how GUI 2 starts Git, always. A project can keep its hooks among its
// files, so a hook could be code of a change, and here it would run outside
// every border. So no hook from a folder runs, whatever core.hooksPath says.
// Commands that the person has set in Git's own configuration do run:
// hook.NAME.command, filter.NAME.smudge and clean, core.fsmonitor.
func Git(args ...string) *exec.Cmd {
	return exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
}
