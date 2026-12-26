package words

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"core/commands/internal/way"
	"core/number"
	"core/storage"
	"core/tracker"
)

var _ = textCommand("hand-in", always, "core hand-in [N] [WHO]                         the report on stdin", forAgents(handIn))

// handIn is `core hand-in [N] [WHO]`: the commit of the caller's folder goes in line
// for main, and once it is there, WHO gets the caller's item. Without WHO it goes
// to whom it already waits to go to, or was going to when it came back. Otherwise it
// is done then, or goes to the reviewer or tester who opened it or gave it back.
func handIn(p Parts, r way.Request) way.Answer {
	if len(r.Words) > 3 || len(r.Words) == 3 && parseNumber(r.Words[1]) == 0 {
		return refused(errForm)
	}
	commit, err := committed(r.Dir)
	if err != nil {
		return refused(err)
	}
	// The queue looks for the commit in the project's repository, and the ref keeps it there.
	var by caller
	if err = p.Store.Act(func(a *storage.Act) (err error) { by, err = whoCalls(a, p, r); return err }); err == nil {
		_, err = git(r.Dir, "push", "--quiet", by.project, commit+":refs/changes/"+commit)
		err = notHandedIn(err)
	}
	if err != nil {
		return refused(err)
	}
	return inOneAct(func(a *storage.Act, p Parts, by caller, words []string, report string) (string, error) {
		var item number.N
		if len(words) > 0 {
			item = parseNumber(words[0])
		}
		if item != 0 {
			words = words[1:]
		} else if item, err = openItem(a, p, by); err != nil {
			return "", err
		}
		to := "" // a second commit does not take it from the reviewer
		if len(words) > 0 {
			to = words[0]
			if err := exists(a, p, by.project, to); err != nil {
				return "", err
			}
		}
		after := tracker.After{Numbers: []number.N{p.Queue.HandIn(a, by.project, commit)}}
		if err := p.Tracker.Pass(a, item, by.name, to, report, after); err != nil {
			return "", fmt.Errorf("Nothing was handed in: %w", err) // the act takes the change back too
		}
		i, _ := p.Tracker.Look(a, item)
		return fmt.Sprintf("%d: %s%s", item, i.With, waits(" after ", after)), nil
	})(p, r)
}

// committed gives the commit of folder, if everything there is in it. It asks Git,
// which is slow, so it is called before the act.
func committed(folder string) (string, error) {
	open, err := git(folder, "status", "--porcelain")
	if err != nil {
		return "", notHandedIn(err)
	}
	if open != "" {
		return "", errors.New("Not committed, nothing was handed in:\n" + open)
	}
	commit, err := git(folder, "rev-parse", "HEAD")
	return strings.TrimSpace(commit), notHandedIn(err)
}

// notHandedIn is nil if err is.
func notHandedIn(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("Nothing was handed in: %w", err)
}

// git runs one command in folder, without the hooks there, and gives what it
// printed. No setting of the user hides a new file from it. A commit that it makes is
// by GUI 2.
func git(folder string, words ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null",
		"-c", "status.showUntrackedFiles=normal", "-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost"}, words...)...)
	cmd.Dir = folder
	var why strings.Builder
	cmd.Stderr = &why
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s in %s: %w\n%s", words[0], folder, err, why.String())
	}
	return string(out), nil
}

// openItem is the one item that the caller can mean: it is with him, or it waits,
// has him as From, and goes to done or back to him, as after an earlier hand-in.
func openItem(a *storage.Act, p Parts, by caller) (number.N, error) {
	var his []tracker.Item
	var lines, passedOn string
	for _, i := range p.Tracker.List(a, by.project) {
		holder := i.With
		line := "\n" + inOneLine(i)
		if i.Waits {
			if i.With != tracker.Done && i.With != i.From {
				if i.From == by.name {
					passedOn += line
				}
				continue // it waits for somebody else
			}
			holder = i.From
		}
		if holder == by.name {
			his = append(his, i)
			lines += line
		}
	}
	switch len(his) {
	case 0:
		if passedOn != "" {
			return 0, fmt.Errorf("Nothing was handed in: %s has no open item. If one that you passed on is meant, say so with core hand-in N:%s", by.name, passedOn)
		}
		return 0, fmt.Errorf("Nothing was handed in: %s has no open item.", by.name)
	case 1:
		return his[0].N, nil
	}
	return 0, errors.New("Nothing was handed in. Say which item is meant, with core hand-in N:" + lines)
}
