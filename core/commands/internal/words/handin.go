package words

import (
	"errors"
	"fmt"
	"slices"

	"core/commands/internal/way"
	"core/mergequeue"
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
	if len(r.Words) > 3 {
		return refused(r, errForm)
	}
	var item number.N
	if len(r.Words) > 1 {
		item = parseNumber(r.Words[1])
	}
	implicit := item == 0
	if len(r.Words) == 3 && implicit {
		return refused(r, isNo("number", r.Words[1]))
	}
	if slices.Contains(r.Words, "") {
		return refused(r, errNoName)
	}
	var by caller
	err := p.Store.Act(func(a *storage.Act) (err error) {
		by, err = whoCalls(a, p, r)
		if err != nil || !implicit {
			return err
		}
		item, err = openItem(a, p, by)
		return err
	})
	if err != nil {
		return refused(r, err)
	}
	commit, err := p.Queue.Take(by.project, r.Dir)
	var open mergequeue.Uncommitted
	if errors.As(err, &open) {
		return refused(r, errors.New("Not committed, nothing was handed in:\n"+string(open)))
	}
	if err != nil {
		return refused(r, fmt.Errorf("Nothing was handed in: %w", err))
	}
	return inOneAct(func(a *storage.Act, p Parts, by caller, words []string, report string) (string, error) {
		if implicit {
			current, err := openItem(a, p, by)
			if err != nil {
				return "", err
			}
			if current != item {
				return "", fmt.Errorf("Nothing was handed in: %s's open item changed from %d to %d.", by.name, item, current)
			}
		} else {
			words = words[1:]
		}
		to := "" // a second commit does not take it from the reviewer
		if len(words) > 0 {
			to = words[0]
			if to == tracker.Done || to == tracker.Dropped { // without WHO it ends by itself, and a change does not drop its item
				return "", tracker.Nobody(to)
			}
		}
		after := tracker.After{Numbers: []number.N{p.Queue.HandIn(a, by.project, commit, item)}}
		if err := p.Tracker.Pass(a, item, by.name, to, report, after, ""); err != nil {
			return "", nothing("handed in", err) // the act takes the change back too
		}
		i, _ := p.Tracker.Look(a, item)
		return fmt.Sprintf("%d: %s%s%s", item, i.With, waits(" after ", after), by.elsewhere(i.Project)), nil
	})(p, r)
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
