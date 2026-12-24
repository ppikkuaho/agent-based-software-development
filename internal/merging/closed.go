package merging

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gui2/internal/sessions"
	"gui2/internal/work"
)

// The two folders of a project for Go in the sandbox. What an agent can write to
// must not be taken over by the check that judges its change.
const (
	ForAgents = "closed" // also for dev run, which runs whatever an agent likes
	forChecks = "closed-checks"
)

// zone is that of every check, as in worker.sh.
const zone = "TZ=Europe/Helsinki"

// Closed is the sandbox with what Go needs in this project, and with one of the
// two folders. The caller adds its own folders and the rest of the environment.
// worker.sh gives a check outside the same values.
func (m Merger) Closed(folder string) (s sessions.Sandbox, err error) {
	s.Env = []string{"PATH=" + m.Path, "GOTOOLCHAIN=local", "GOFLAGS=-trimpath"}
	// Each is named by itself, so that no link can take its place: worker.sh clears them from outside.
	for _, v := range [][2]string{{"GOCACHE", "gocache"}, {"GOMODCACHE", "gomodules"}, {"GOTMPDIR", "gotmp"}} {
		path := filepath.Join(m.Dir, folder, v[1])
		if err = os.MkdirAll(path, 0700); err != nil {
			return s, err
		}
		s.Write, s.Env = append(s.Write, path), append(s.Env, v[0]+"="+path)
	}
	modules, err := m.modules()
	if modules != "" {
		s.Read, s.Env = []string{modules}, append(s.Env, "GOPROXY=file://"+modules, "GOSUMDB=off")
	}
	return s, err
}

// Inside is one command in the sandbox, or all of a turn: its empty home, the
// socket that GUI2_DOOR names if it has a door, and the words before a command.
type Inside struct {
	Home, Door string
	Words      []string
	Leave      func() error // ends what it left running, and removes its home
}

// Enter makes the sandbox for a command or a turn that has this place for itself.
func (m Merger) Enter(folder, place string, door bool, read, write []string, env ...string) (*Inside, error) {
	s, err := m.Closed(folder)
	if err != nil {
		return nil, err
	}
	for _, path := range read {
		real, err := filepath.EvalSymlinks(path) // The rules know only real paths.
		if errors.Is(err, os.ErrNotExist) {
			continue // There is nothing to read.
		}
		if err != nil {
			return nil, err
		}
		s.Read = append(s.Read, real)
	}
	for _, path := range write {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		s.Write = append(s.Write, real)
	}
	own := ownFolder(place)
	in := &Inside{Home: own + "/home", Leave: func() error { return leave(place) }}
	s.Write = append(s.Write, in.Home, own+"/tmp") // Not own itself, where leave reads what to end.
	if door {
		in.Door = own + "/door"
		s.Door = in.Door
	}
	s.Env = append(append(s.Env, env...), "HOME="+in.Home, "TMPDIR="+own+"/tmp")
	text, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	if err = in.Leave(); err == nil {
		err = errors.Join(os.Mkdir(own, 0700), os.Mkdir(in.Home, 0700), os.Mkdir(own+"/tmp", 0700), os.WriteFile(own+"/sandbox", text, 0600))
	}
	if err == nil {
		in.Words, err = s.Command()
	}
	if err != nil {
		return nil, errors.Join(err, in.Leave())
	}
	return in, nil
}

// ownFolder is short, because the path of a socket can have only 104 characters,
// and the same again for a place, so that leave finds what a kill left there.
func ownFolder(place string) string {
	return fmt.Sprintf("/private/tmp/gui2-%.8x", sha256.Sum256([]byte(place)))
}

// leave ends what still runs in the sandbox that was made for this place, by
// whatever process, and removes its folder.
func leave(place string) error {
	own := ownFolder(place)
	text, err := os.ReadFile(own + "/sandbox")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var s sessions.Sandbox
	if json.Unmarshal(text, &s) == nil { // Until it is written to its end, nothing has run.
		if err = s.End(); err != nil {
			return err
		}
	}
	return removeAll(own)
}

// removeAll also removes folders that a command has left without write permission.
func removeAll(folder string) error {
	_ = exec.Command("chmod", "-R", "u+rwx", folder).Run()
	return os.RemoveAll(folder)
}

// RunsOf is the folder for the dev runs of a ticket whose folder is closed.
// Each has one of its own in there, so that two at once do not meet.
func RunsOf(root string) string { return root + ".runs" }

// EndRuns ends and removes what killed dev runs of such a ticket left.
func EndRuns(root string) error {
	runs, err := os.ReadDir(RunsOf(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, run := range runs {
		err = errors.Join(err, leave(filepath.Join(RunsOf(root), run.Name())))
	}
	if err != nil {
		return err // What is still there names the sandbox to end the next time.
	}
	return removeAll(RunsOf(root))
}

const useNotRun = "Not run: a model in the sandbox can build here, so no version comes into use by itself."

// notRun records a good version as a failed use, which is how the test engineer
// hears of it. Later ones record nothing while that is the last row, see usable.
func (m Merger) notRun(s *work.Store, r round, output string, env []string) error {
	now := time.Now().Format(time.RFC3339Nano)
	t := work.Trial{Test: use, Version: r.version, Began: now, Ended: now, Outcome: work.Fail, Folder: output}
	quote := func(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }
	command := "cd " + quote(m.Workspace) + " &&" // Not the checkout: the tests could write there.
	for _, v := range env {
		name, value, _ := strings.Cut(v, "=")
		command += " " + name + "=" + quote(value)
	}
	text := fmt.Sprintf("%s After the reviews, run it yourself if one should: %s sh -c %s. You are not told again while this is so.\n", useNotRun, command, quote(r.Use))
	if err := os.WriteFile(Output(t), []byte(text), 0600); err != nil {
		return err
	}
	return s.RecordTrial(t)
}

func wasNotRun(t work.Trial) bool {
	text, _ := os.ReadFile(Output(t))
	return strings.HasPrefix(string(text), useNotRun)
}
