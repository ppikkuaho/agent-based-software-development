package execution

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

func interfaceDelegate() sessions.Role { return sessions.Role{Model: "gpt-6.3-astra"} }

// The architect supplies the assignment. Both delegates get the same material
// and settings but have independent starts, evidence and output files.
func (r Runner) Delegate(actor project.Session, pair work.ProposalPair, effort string) error {
	calls, err := work.ProposalLaunches(r.Project, pair.Key)
	if err != nil {
		return err
	}
	role := interfaceDelegate()
	start := func(call work.Launch) error {
		// A repeated handoff collects the original calls. ReserveProposal
		// still serializes competing first starts at the launch boundary.
		if call.Evidence != "" && call.NotStarted == "" {
			return nil
		}
		_, err := r.startProposal(actor, pair.Parent, pair.Key, call.Job, role, effort)
		return err
	}
	first := make(chan error, 1)
	go func() { first <- start(calls[0]) }()
	second := start(calls[1])
	return errors.Join(<-first, second)
}

type ProposalResult struct {
	work.Launch
	State       string
	Destination string `json:",omitempty"`
	Reply       string `json:",omitempty"`
	Issue       string `json:",omitempty"`
}

// Read both calls even when the caller missed the original command reply.
// A returned proposal is material for the architect, not a judgment on it.
func ProposalResults(p project.Project, key string) ([]ProposalResult, error) {
	calls, err := work.ProposalLaunches(p, key)
	if err != nil {
		return nil, err
	}
	dir, err := p.ExistingOperations()
	if err != nil {
		return nil, err
	}
	var results []ProposalResult
	for _, call := range calls {
		result := ProposalResult{Launch: call, State: "uncertain"}
		if err := result.read(dir); err != nil {
			result.Issue = err.Error()
		}
		results = append(results, result)
	}
	return results, nil
}

func (r *ProposalResult) read(dir string) error {
	if r.Evidence == "" || r.NotStarted != "" {
		r.State = "not started"
		return nil
	}
	r.Destination = filepath.Join(r.Evidence, "proposal.md")
	live, err := ownerLive(initialLock(dir, r.Job))
	if err != nil {
		return err
	}
	if live {
		r.State = "in progress"
		return nil
	}
	data, err := os.ReadFile(filepath.Join(r.Evidence, "result.json"))
	if err != nil {
		return err
	}
	var result roleResult
	if err = json.Unmarshal(data, &result); err != nil {
		return err
	}
	if r.Session == nil || *r.Session != result.Outcome.Session {
		return errors.New("unconfirmed delegate session")
	}
	r.Reply = result.Outcome.Summary
	if result.Issue != "" || (result.Outcome.Status != "done" && result.Outcome.Status != "replied") {
		r.State = "failed"
		r.Issue = result.Issue
		return nil
	}
	info, err := os.Lstat(r.Destination)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info == nil || !info.Mode().IsRegular() || info.Size() == 0 || strings.TrimSpace(r.Reply) == "" {
		r.State = "incomplete"
		return nil
	}
	r.State = "returned"
	return nil
}
