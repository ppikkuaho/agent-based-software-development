package execution

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"gui2/internal/development"
	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

// checkout makes the folder of a new implementer. While the project's list names
// a model in the sandbox, it has a repository of its own, whoever builds. So it has
// if an earlier implementer of the ticket had one, because Git in that folder starts
// what its agent chose. The file beside it says so from then on, whatever becomes
// of the list.
func (r Runner) checkout(dir, root, base string, earlier []work.Earlier) (development.Workspace, error) {
	closed, err := work.Sandboxed(dir)
	for _, e := range earlier {
		if err == nil && !closed && e.Worktree != "" {
			var c *development.Closed
			c, err = development.OpenClosed(r.Project, e.Worktree)
			closed = c != nil
		}
	}
	if err != nil {
		return development.Workspace{}, err
	}
	if closed {
		return development.CheckoutClosed(r.Project, root, base)
	}
	return development.Checkout(r.Project, root, base)
}

// enclose puts each command of an implementer with such a folder into the sandbox
// for one turn. Freehand, the calls of the model and the login stay outside. The
// commands get nothing of the environment of h. serve opens the door for the
// conversation, or closes it for good if its ticket could not be recorded for it,
// which is the error that it gets and returns. leave ends the door and whatever
// still runs inside, also in the sandboxes of dev runs that were killed. If the
// model is of another maker, Freehand is told which names not to send, and what
// comes through the door is not. For any other folder nothing changes.
func (r Runner) enclose(h *sessions.Headless, read []string) (serve func(project.Session, error) error, leave func() error, err error) {
	c, err := development.OpenClosed(r.Project, h.Directory)
	if c == nil || err != nil {
		return func(_ project.Session, err error) error { return err }, func() error { return nil }, err
	}
	dir, err := r.Project.Operations()
	if err != nil {
		return nil, nil, err
	}
	m, err := r.Merger(r.Project)
	if err != nil {
		return nil, nil, err
	}
	m.Path = r.Bin + string(os.PathListSeparator) + m.Path
	// Freehand gives a new conversation its name later than this. So an empty folder
	// stands for the conversation's own, and tool_bash puts that one in its place.
	own := filepath.Join(dir, "conversation")
	if err = os.MkdirAll(own, 0700); err != nil {
		return nil, nil, err
	}
	if err = merging.EndRuns(h.Directory); err != nil { // of a turn that was killed itself
		return nil, nil, err
	}
	// Without the last one an ignored __pycache__ would keep a finished folder for good.
	in, err := m.Enter(merging.ForAgents, h.Directory, true, append([]string{r.Bin, own}, read...), []string{h.Directory},
		"USER=local", "LOGNAME=local", "PYTHONDONTWRITEBYTECODE=1")
	if err != nil {
		return nil, nil, err
	}
	door, err := sessions.OpenDoor(in.Door)
	if err != nil {
		return nil, nil, errors.Join(err, in.Leave())
	}
	var names []string
	if h.Connection != "" {
		if names, err = sessions.Names(r.Project.Workspace); err != nil {
			door.Close()
			return nil, nil, errors.Join(err, in.Leave())
		}
	}
	words, err := json.Marshal(in.Words)
	if err != nil {
		panic(err)
	}
	outside := *h // What comes through the door has the environment of any implementer.
	h.Env = append(h.Env, "GUI2_COMMANDS="+strings.ReplaceAll(string(words), own, "GUI2_CONVERSATION"))
	if h.Connection != "" {
		given, _ := json.Marshal(names) // strings
		h.Env = append(h.Env, "GUI2_NAMES="+string(given))
	}
	serve = func(ref project.Session, err error) error {
		if err != nil {
			door.Close()
		} else {
			door.Serve(outside, ref)
		}
		return err
	}
	return serve, func() error {
		door.Close()
		return errors.Join(merging.EndRuns(h.Directory), in.Leave())
	}, nil
}
