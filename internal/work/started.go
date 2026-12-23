package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gui2/internal/project"
)

// A design can be held, returned or released again after a ticket built on it
// has started. The ticket then stands still until the manager says whether it
// goes on as ordered or is withdrawn. The decision holds for exactly what the
// manager could see: another change asks again.
const startedSchema = `
CREATE TABLE IF NOT EXISTS started_decisions (
 ticket TEXT NOT NULL REFERENCES tickets(ticket), decision TEXT NOT NULL CHECK(decision IN ('keep','withdraw')),
 basis TEXT NOT NULL, reason TEXT NOT NULL, recorded TEXT NOT NULL, PRIMARY KEY(ticket,basis)
);
CREATE VIEW IF NOT EXISTS withdrawn AS SELECT ticket FROM started_decisions WHERE decision='withdraw';`

type StartedDecision struct {
	Ticket, Decision, Reason string
	Basis                    string `json:"-"` // what the manager had seen
}

// Affected is a started ticket whose design changed. Basis identifies the
// change, and Change says it in words.
type Affected struct{ Ticket, Basis, Change string }

// claimInputs returns the design releases a started ordinary ticket rests on,
// or none for a prepared one. Only an explicit impact review can advance the
// release for a covered output. Do not renew external waits. A finished ticket
// has none: the assessment of its stage checks the stages it was built on.
func claimInputs(tx *sql.Tx, ticket string) ([]PlanningRequest, error) {
	var raw string
	var finished bool
	err := tx.QueryRow(`SELECT inputs,completed IS NOT NULL FROM normal_claims JOIN tickets USING(ticket) WHERE ticket=?`, ticket).Scan(&raw, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		// A coordinator's fix is scoped to the original published stage.
		var in PlanningRequest
		err = tx.QueryRow(`SELECT revision,review FROM fix_authority WHERE ticket=?`, ticket).Scan(&in.Output, &in.Release)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return []PlanningRequest{in}, err
	}
	if err != nil {
		return nil, err
	}
	var in orderInputs
	if err = json.Unmarshal([]byte(raw), &in); err != nil {
		return nil, err
	}
	for i := range in.Plans {
		req := &in.Requests[i]
		if err = tx.QueryRow(`SELECT r.review FROM normal_coverage c JOIN releases r
   ON r.stage=c.release_key AND r.revision=c.revision JOIN planning_reviews p ON p.ref=r.review
   WHERE c.ticket=? AND c.revision=? ORDER BY p.rowid DESC LIMIT 1`, ticket, req.Output).Scan(&req.Release); err != nil {
			return nil, err
		}
	}
	if finished {
		return in.Requests[:len(in.Plans)], nil
	}
	return in.Requests, nil
}

// settled says that the manager has decided that this ticket goes on as
// ordered, and that nothing under it has changed since.
func settled(tx *sql.Tx, ticket string) (bool, error) {
	var decided bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM started_decisions WHERE ticket=?)`, ticket).Scan(&decided); err != nil || !decided {
		return false, err
	}
	inputs, err := claimInputs(tx, ticket)
	if err != nil {
		return false, err
	}
	a, err := change(tx, ticket, inputs)
	return a == nil, err
}

// change compares what a ticket rests on with today's decisions. It is empty
// if nothing changed, or if the manager kept the ticket after this change.
func change(tx *sql.Tx, ticket string, inputs []PlanningRequest) (*Affected, error) {
	a := Affected{Ticket: ticket}
	var changes []string
	for _, in := range inputs {
		r, err := latestPlanning(tx, in.Output)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, ErrStale
		}
		err = currentNormalReview(tx, in.Output, in.Release)
		if err != nil && !errors.Is(err, ErrStale) {
			return nil, err
		}
		var basis string // the architecture's decision under this design
		if e := tx.QueryRow(`SELECT coalesce(a.review,'') FROM `+currentOffer+` JOIN design_state a USING(revision)
 WHERE a.assignment=(SELECT d.assignment FROM planning_reviews p JOIN design_reviews d ON d.ref=p.source WHERE p.ref=?)`, r.Ref).Scan(&basis); e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
		a.Basis += r.Ref + " " + basis + " "
		if err == nil {
			continue
		}
		what := "rests on an architecture that changed"
		switch {
		case r.Decision == "return":
			what = "was returned"
		case r.Decision == "hold":
			what = "is held"
		case r.Ref != in.Release:
			what = "was released again"
		}
		changes = append(changes, "design "+in.Output+" "+what)
	}
	if len(changes) == 0 {
		return nil, nil
	}
	a.Change = strings.Join(changes, ", ")
	var decision string
	err := tx.QueryRow(`SELECT decision FROM started_decisions WHERE ticket=? AND basis=?`, ticket, a.Basis).Scan(&decision)
	if errors.Is(err, sql.ErrNoRows) {
		return &a, nil
	}
	if err != nil || decision == "keep" {
		return nil, err
	}
	return &a, nil
}

func affected(tx *sql.Tx) ([]Affected, error) {
	// A landing under way finishes. Its result is a fact either way.
	tickets, err := strs(tx, `SELECT DISTINCT a.ticket FROM attempts a JOIN tickets t USING(ticket) WHERE t.completed IS NULL AND ticket IN `+ordinary+`
 AND ticket NOT IN (SELECT ticket FROM withdrawn) AND NOT EXISTS(SELECT 1 FROM landings l WHERE l.ticket=a.ticket AND l.observation IS NULL) ORDER BY a.ticket`)
	if err != nil {
		return nil, err
	}
	var result []Affected
	for _, ticket := range tickets {
		inputs, err := claimInputs(tx, ticket)
		if err != nil {
			return nil, err
		}
		a, err := change(tx, ticket, inputs)
		if err != nil {
			return nil, err
		}
		if a != nil {
			result = append(result, *a)
		}
	}
	return result, nil
}

// Affected lists the started tickets that wait for the manager's decision.
func (s *Store) Affected() ([]Affected, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return affected(tx)
}

// DecideStarted lets such a ticket go on as ordered, or withdraws it: it frees
// its slot, will not land and completes nothing. Its history stays.
func (s *Store) DecideStarted(manager project.Session, d StartedDecision) error {
	if manager != s.project.Manager {
		return ErrAuthority
	}
	if strings.TrimSpace(d.Reason) == "" || (d.Decision != "keep" && d.Decision != "withdraw") {
		return errors.New("keep or withdraw, and the reason, required")
	}
	return s.change(func(tx *sql.Tx) error {
		list, err := affected(tx)
		if err != nil {
			return err
		}
		for _, a := range list {
			if a.Ticket == d.Ticket {
				_, err = tx.Exec(`INSERT INTO started_decisions(ticket,decision,basis,reason,recorded) VALUES(?,?,?,?,?)`, d.Ticket, d.Decision, a.Basis, d.Reason, now())
				return err
			}
		}
		return fmt.Errorf("ticket %s has not started, is finished or being landed, or its design has not changed", d.Ticket)
	})
}

// StartedDecisions returns the decisions with the worker each one concerns.
func (s *Store) StartedDecisions() (map[project.Session]StartedDecision, error) {
	rows, err := s.db.Query(`SELECT d.ticket,d.decision,d.reason,d.basis,t.home,t.session FROM started_decisions d JOIN targets t USING(ticket) JOIN tickets USING(ticket)
 WHERE completed IS NULL ORDER BY d.rowid,t.attempt`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[project.Session]StartedDecision{}
	for rows.Next() {
		var d StartedDecision
		var worker project.Session
		if err = rows.Scan(&d.Ticket, &d.Decision, &d.Reason, &d.Basis, &worker.Home, &worker.ID); err != nil {
			return nil, err
		}
		result[worker] = d // the latest
	}
	return result, rows.Err()
}

func isWithdrawn(q queryer, ticket string) (is bool, err error) {
	err = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM withdrawn WHERE ticket=?)`, ticket).Scan(&is)
	return is, err
}
