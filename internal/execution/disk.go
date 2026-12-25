package execution

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"gui2/internal/project"
)

// LeastFree is how many GB have to be free before anybody new starts. It is more
// than the 10 that the workers and the owner want, so that work under way ends well.
const LeastFree = 13

// FreeDisk is how many GB are free where the project's records are, counted as in
// worker.sh.
func FreeDisk(p project.Project) (float64, error) {
	dir, err := p.ExistingOperations()
	if err != nil {
		return 0, err
	}
	out, err := exec.Command("df", "-Pk", dir).Output()
	if err != nil {
		return 0, fmt.Errorf("the free disk cannot be told: df: %w", err)
	}
	_, line, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if fields := strings.Fields(line); len(fields) > 3 {
		if blocks, err := strconv.ParseInt(fields[3], 10, 64); err == nil {
			return float64(blocks) / (1024 * 1024), nil
		}
	}
	return 0, fmt.Errorf("the free disk cannot be told: df says %q", out)
}
