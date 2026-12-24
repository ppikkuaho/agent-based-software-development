package execution

import (
	"encoding/json"
	"errors"
	"io"

	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/work"
)

// MainFails tells the test engineer once that a commit on main does not pass a
// check.
func MainFails(p project.Project, s *work.Store) func(commit, check, output string) error {
	return func(commit, check, output string) error {
		to, err := Runner{Project: p}.testEngineer(s)
		if err == nil {
			_, err = tell(p, s, to, "main "+commit+" "+check, mainFails(commit, check, output))
		}
		return err
	}
}

// Submit waits for the outcome of a commit and prints it. A refusal is a
// failure of the command, as with a check. Waiting is none. bring, if set, gives
// the commit that whoever submits has for the version of main in a refusal.
func Submit(p project.Project, s *work.Store, m work.Merge, bring func(main string) (string, error), out io.Writer) error {
	if _, err := ReadSettings(p); err != nil {
		return err
	}
	Continue(p) // Whoever looks at the project sees to the line if the merge dies.
	a, err := merging.Submit(s, m, func() error { return Merge(p) })
	if err != nil {
		return err
	}
	if bring != nil && a.Outcome == work.NotMerged && a.Main != "" {
		if a.Main, err = bring(a.Main); err != nil {
			return err
		}
	}
	e := json.NewEncoder(out)
	e.SetEscapeHTML(false)
	if err = e.Encode(a); err == nil && a.Outcome == work.NotMerged {
		err = errors.New("not merged")
	}
	return err
}
