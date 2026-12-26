package words

import (
	"fmt"
	"strconv"
	"time"

	"core/commands/internal/way"
	"core/machines"
	"core/number"
	"core/storage"
	"core/tracker"
)

const (
	// longest is how long an agent sits waiting for a run before it is told later.
	longest = 10 * time.Minute

	// goesOn is the exit when the run has not ended yet. It is not 0, so that
	// `core run ... && core hand-in` does not go on.
	goesOn = 75
)

var _ = command("run", `core run 'COMMAND' [limit 2h]
                                               on a copy of your folder; it ends after the limit in project.json, or 300 seconds.
                                               A longer test names its own limit, and never runs on this Mac
core run stop N`, forAgents(run))

// run is `core run 'COMMAND' [limit 2h]` and `core run stop N`. While the command waits, it
// asks with `run wait N SINCE COMMAND`, so the program keeps nothing about it.
func run(p Parts, r way.Request) way.Answer {
	words := r.Words[1:]
	switch {
	case len(words) == 1 && words[0] != "":
		return begin(p, r, words[0], 0)
	case len(words) == 3 && words[0] != "" && words[1] == "limit":
		if limit, err := time.ParseDuration(words[2]); err == nil && limit > 0 {
			return begin(p, r, words[0], limit)
		}
	case len(words) == 2 && words[0] == "stop":
		return inOneAct(stop)(p, r)
	case len(words) == 4 && words[0] == "wait":
		since, err := strconv.ParseInt(words[2], 10, 64)
		if n := parseNumber(words[1]); n != 0 && err == nil {
			return wait(p, r, n, time.Unix(since, 0), words[3])
		}
	}
	return refused(errForm)
}

func begin(p Parts, r way.Request, command string, limit time.Duration) way.Answer {
	var n number.N
	err := p.Store.Act(func(a *storage.Act) error {
		by, err := whoCalls(a, p, r)
		if err != nil {
			return err
		}
		agent, _ := p.Agents.Look(a, by.name)
		if agent.Folder == "" {
			return fmt.Errorf("%s has no folder here to run it in. Nothing was done.", by.name)
		}
		n = p.Machines.Run(a, agent.Folder, command, machines.OnCopy, limit)
		return nil
	})
	if err != nil {
		return refused(err)
	}
	return way.Answer{
		Text: fmt.Sprintln(n),
		Ask:  []string{"run", "wait", fmt.Sprint(n), fmt.Sprint(time.Now().Unix()), command},
	}
}

// wait looks once. The act that ends the waiting also sees that the run is still
// open, so its end cannot slip through between the two.
func wait(p Parts, r way.Request, n number.N, since time.Time, command string) (answer way.Answer) {
	err := p.Store.Act(func(a *storage.Act) error {
		report, ok := p.Machines.Look(a, n)
		if !ok {
			return noRun(n)
		}
		if report.Is != number.Open {
			answer = ended(n, report)
			return nil
		}
		if agent, _ := p.Agents.Look(a, r.Agent); !agent.Waiting && time.Since(since) < longest {
			answer = way.Answer{Ask: r.Words}
			return nil
		}
		stands := "goes on"
		if report.Where == "" {
			stands = "has not begun" + because(report.State)
		}
		answer = way.Answer{
			Text: fmt.Sprintf("%d %s. You will be told when it ends; core read %d shows it.\n", n, stands, n),
			Exit: goesOn,
		}
		after := tracker.After{Numbers: []number.N{n}}
		if err := p.Tracker.Wake(a, r.Agent, fmt.Sprintf("%d: core run '%s'", n, command), after); err != nil {
			return err
		}
		return p.Tracker.Wake(a, r.Agent, "", after) // left alone until then; second, so the message is there first
	})
	if err != nil {
		return refused(err)
	}
	return answer
}

func ended(n number.N, report machines.Report) way.Answer {
	said := fmt.Sprint(n)
	if report.Output != "" {
		said = line(report.Output) + said
	}
	if report.Where != "" { // it may have been stopped before it had a machine
		said += " on " + report.Where
	}
	exit := report.Exit
	if report.Is == number.Bad && exit == 0 {
		exit = 1
	}
	said += fmt.Sprintf(": exit %d, %.0f s%s%s\n", exit, report.Used.Took.Seconds(), cost(report.Used), because(report.State))
	return way.Answer{Text: said, Exit: exit}
}

func stop(a *storage.Act, p Parts, _ caller, words []string, _ string) (string, error) {
	n := parseNumber(words[1])
	if n == 0 {
		return "", errForm
	}
	report, ok := p.Machines.Look(a, n)
	if !ok {
		return "", noRun(n)
	}
	if report.Is != number.Open {
		return "", fmt.Errorf("%d has already ended.", n)
	}
	p.Machines.Stop(a, n)
	return fmt.Sprint(n, " stopped"), nil
}

func noRun(n number.N) error { return fmt.Errorf("There is no run %d.", n) }
