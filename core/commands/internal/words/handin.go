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

var _ = command("hand-in", "core hand-in [N]                               the report on stdin", handIn)

// handIn is `core hand-in [N]`: the commit of the caller's folder goes in line for
// main, and the caller's item is done once it is there.
func handIn(p Parts, r way.Request) way.Answer {
	if len(r.Words) > 2 || len(r.Words) == 2 && parseNumber(r.Words[1]) == 0 {
		return refused(errForm)
	}
	commit, err := committed(r.Dir)
	if err != nil {
		return refused(err)
	}
	return inOneAct(func(a *storage.Act, p Parts, by caller, words []string, report string) (string, error) {
		var item number.N
		if len(words) == 1 {
			item = parseNumber(words[0])
		} else if item, err = openItem(a, p, by); err != nil {
			return "", err
		}
		after := tracker.After{Numbers: []number.N{p.Queue.HandIn(a, by.project, commit)}}
		if err := p.Tracker.Pass(a, item, by.name, "done", report, after); err != nil {
			return "", fmt.Errorf("Nothing was handed in: %w", err) // the act takes the change back too
		}
		return fmt.Sprintf("%d: done%s", item, waits(" after ", after)), nil
	})(p, r)
}

// committed gives the commit of folder, if everything there is in it. It asks Git,
// which is slow, so it is called before the act.
func committed(folder string) (string, error) {
	open, err := git(folder, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if open != "" {
		return "", errors.New("Not committed, nothing was handed in:\n" + open)
	}
	commit, err := git(folder, "rev-parse", "HEAD")
	return strings.TrimSpace(commit), err
}

func git(folder string, words ...string) (string, error) {
	cmd := exec.Command("git", words...)
	cmd.Dir = folder
	var why strings.Builder
	cmd.Stderr = &why
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("Nothing was handed in: git %s in %s: %w\n%s", words[0], folder, err, why.String())
	}
	return string(out), nil
}

// openItem is the one item that the caller can mean: it is with him, or it waits,
// has him as From, and goes to done or back to him, as after an earlier hand-in.
func openItem(a *storage.Act, p Parts, by caller) (number.N, error) {
	var his []tracker.Item
	var lines string
	for _, i := range p.Tracker.List(a, by.project) {
		holder := i.With
		if len(i.After.Numbers) > 0 || !i.After.Time.IsZero() {
			if i.With != "done" && i.With != i.From {
				continue // it waits for somebody else
			}
			holder = i.From // With is only who gets it afterwards
		}
		if holder == by.name {
			his = append(his, i)
			first, _, _ := strings.Cut(strings.TrimSpace(i.Text), "\n")
			lines += fmt.Sprintf("\n%d %s: %s", i.N, stands(i), first)
		}
	}
	switch len(his) {
	case 0:
		return 0, fmt.Errorf("Nothing was handed in: %s has no open item.", by.name)
	case 1:
		return his[0].N, nil
	}
	return 0, errors.New("Nothing was handed in. Say which item is meant, with core hand-in N:" + lines)
}
