package development

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Begun is a check that was begun in the background and whose end nobody has
// been told yet. Without a result its Outcome is empty.
type Begun struct {
	Run, Revision, Outcome string
	Followed               bool // some process sends, awaits or collects it
}

// note is what is kept of it beside the runs, so that nobody has to search all
// of them. Its name begins with the worktree and ends with the run.
type note struct {
	Attempt  int // of the ticket whose worktree it is; the next one is not told
	Key      string
	Revision string
}

func (c GoCheck) notes() string { return filepath.Join(c.Runs, "background") }

func (c GoCheck) note(root, run string) string {
	return filepath.Join(c.notes(), filepath.Base(root)+"."+run)
}

// Begin records what is asked at the commit and starts nothing. The same
// request while it is unfinished, however it was begun, names the same run.
func (c GoCheck) Begin(w Workspace, what What, attempt int) (Result, error) {
	revision, checks, err := c.resolve(w, what)
	if errors.Is(err, errWrongFile) {
		return c.wrong(revision, err)
	}
	if err != nil {
		return Result{}, err
	}
	lock, r, key, err := c.claim(w, revision, checks)
	if err != nil {
		if lock != nil || key == "" {
			lock.Close()
			return Result{}, err
		}
		var pending error
		if r, pending = c.pending(key, revision); pending != nil || r == nil {
			return Result{}, errors.Join(err, pending)
		}
	} else {
		lock.Close() // Before the note, which sets off whoever follows it.
	}
	data, err := json.Marshal(note{attempt, key, revision})
	if err != nil {
		return Result{}, err
	}
	if err = os.MkdirAll(c.notes(), 0700); err != nil {
		return Result{}, err
	}
	if err = written(c.notes(), data, func(path string) error { return os.Rename(path, c.note(w.Root, r.Run)) }); err != nil {
		return Result{}, err
	}
	return c.Result(r.Run)
}

// Noted differs once a check was begun in the background, in any worktree.
func (c GoCheck) Noted() time.Time {
	info, err := os.Stat(c.notes())
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// Background is what was begun in the worktree during this attempt and is not
// forgotten yet. It does not ask the pool.
func (c GoCheck) Background(root string, attempt int) ([]Begun, error) {
	entries, err := os.ReadDir(c.notes())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []Begun
	for _, entry := range entries {
		run, ours := strings.CutPrefix(entry.Name(), filepath.Base(root)+".")
		if !ours {
			continue
		}
		data, err := os.ReadFile(c.note(root, run))
		if err != nil {
			return nil, err
		}
		var n note
		if err = json.Unmarshal(data, &n); err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if n.Attempt != attempt {
			continue
		}
		b := Begun{Run: run, Revision: n.Revision}
		// The lock first: whoever holds it records the result before letting go.
		if b.Followed, err = held(filepath.Join(c.Runs, n.Key+".lock")); err != nil {
			return nil, err
		}
		if done, err := c.ended(run); err != nil {
			return nil, err
		} else if done {
			r, err := c.Result(run)
			if err != nil {
				return nil, err
			}
			b.Outcome = r.Outcome
		}
		all = append(all, b)
	}
	return all, nil
}

// Forget ends the interest in a background check. Its run stays.
func (c GoCheck) Forget(root, run string) error { return os.Remove(c.note(root, run)) }

func held(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// Follow sends or collects a run that was begun, and waits for its end. The
// worktree can have moved on, so it takes the commit from the repository. It
// reports false if there was nothing to do, or another process does it.
func (c GoCheck) Follow(repository, run string) (bool, error) {
	if !validRun(run) {
		return false, errRunName
	}
	r, key, err := c.request(run)
	if err != nil {
		return false, err
	}
	lock, err := lockCheck(filepath.Join(c.Runs, key+".lock"))
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if done, err := c.ended(run); done || err != nil {
		return false, err
	}
	// What an earlier process recorded meanwhile counts, not what was read before.
	if r, _, err = c.request(run); err != nil {
		return false, err
	}
	if err = c.outdated(r); errors.Is(err, errChanged) {
		return true, c.abandon(r, err)
	}
	_, err = c.complete(context.Background(), Workspace{Root: repository}, r, key, true)
	if done, e := c.ended(run); done || e != nil {
		return true, e // Also an unavailable check has ended, and its result says why.
	}
	return true, err
}
