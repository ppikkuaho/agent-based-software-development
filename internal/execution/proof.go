package execution

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gui2/internal/project"
	"gui2/internal/sessions"
)

// start is the one way to start Freehand. While app/trying is there, the build
// in use leaves the path of the log in app/starting until Freehand reports the
// conversation. Then both go: the build can start agents. keeper.sh reads them.
func start(h sessions.Headless, task string, log *os.File, authorize func() error, attach func(project.Session) error) (sessions.Outcome, error) {
	build, _ := filepath.EvalSymlinks(filepath.Dir(h.Binary))
	app := filepath.Dir(build)
	starting, trying := filepath.Join(app, "starting"), filepath.Join(app, "trying")
	current := func() bool {
		now, err := filepath.EvalSymlinks(filepath.Join(app, "current"))
		return err == nil && now == build
	}
	noted, made := false, false
	out, err := h.Start(task, log, func() error {
		if err := authorize(); err != nil {
			return err
		}
		if err := h.Refused(); err != nil { // Before the note: this is not the build's fault.
			return err
		}
		if _, err := os.Stat(trying); err != nil || !current() {
			return nil
		}
		noted = true
		// The first failed start counts. Another try must not make it younger.
		f, err := os.OpenFile(starting, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_, err = fmt.Fprintln(f, log.Name())
			made = true
			err = errors.Join(err, f.Close())
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			fmt.Fprintln(log, "gui2:", err) // The agent can start all the same.
		}
		return nil
	}, func(ref project.Session) error {
		if noted && current() {
			os.Remove(starting)
			os.Remove(trying)
		}
		noted = false
		return attach(ref)
	})
	var failed *sessions.StartFailure
	if made && errors.As(err, &failed) && failed.Refusal {
		os.Remove(starting) // Not the build's fault either.
	}
	// Read it before the line below. The log of a later turn has earlier turns.
	if h.Resume == nil && errors.Is(err, sessions.ErrNoSession) {
		if said := lastLine(log.Name()); said != "" {
			err = fmt.Errorf("%w: %s", err, said)
		}
	}
	if noted && err != nil {
		fmt.Fprintln(log, "gui2:", err) // A program that cannot run says nothing itself.
	}
	return out, err
}

// lastLine is the last that is not empty, up to 300 characters of it.
func lastLine(file string) string {
	text, _ := os.ReadFile(file) // Without it the reason is only shorter.
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	last := []rune(strings.TrimSpace(lines[len(lines)-1]))
	return string(last[:min(len(last), 300)])
}
