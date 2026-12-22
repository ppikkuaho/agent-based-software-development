package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"gui2/internal/project"
)

// The original reviewer records the recheck of the published fix. Its
// evidence stays available for any subsequent judgment by the decision owner.
type FixStatus struct {
	Started           bool
	Ticket            string
	IntegratedVersion string          `json:",omitempty"`
	Recheck           *RecheckReceipt `json:",omitempty"`
}

type Recheck struct {
	Decision, IntegratedVersion, Result, ConditionEvidence, AffectedBehavior string
}

type RecheckReceipt struct{ Revision, Result, Recorded string }

const recheckSchema = `
CREATE TABLE IF NOT EXISTS finding_rechecks (
 decision TEXT PRIMARY KEY NOT NULL REFERENCES finding_fixes(decision),
 revision TEXT UNIQUE NOT NULL, result TEXT NOT NULL, recorded TEXT NOT NULL
);`

func fixStatus(q queryer, decision string) (*FixStatus, error) {
	var f FixStatus
	var r RecheckReceipt
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM attempts WHERE ticket=f.ticket),f.ticket,coalesce(json_extract(l.observation,'$.Combined'),''),
 coalesce(c.revision,''),coalesce(c.result,''),coalesce(c.recorded,'')
 FROM finding_fixes f LEFT JOIN completions a USING(ticket)
 LEFT JOIN landings l USING(ticket,attempt) LEFT JOIN finding_rechecks c USING(decision)
 WHERE f.decision=?`, decision).Scan(&f.Started, &f.Ticket, &f.IntegratedVersion, &r.Revision, &r.Result, &r.Recorded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Revision != "" {
		f.Recheck = &r
	}
	return &f, nil
}

// Use the report's physical launch, not a caller-supplied reviewer name.
func recheckTarget(q queryer, actor project.Session, decision string) (FixStatus, error) {
	var attached bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_decisions d
 JOIN review_reports r ON r.revision=d.report JOIN initial_launches l ON l.evidence=r.launch
 WHERE d.revision=? AND l.home=? AND l.session=?)`, decision, actor.Home, actor.ID).Scan(&attached)
	if err != nil {
		return FixStatus{}, err
	}
	if !attached {
		return FixStatus{}, ErrAuthority
	}
	f, err := fixStatus(q, decision)
	if err != nil {
		return FixStatus{}, err
	}
	if f == nil || f.IntegratedVersion == "" {
		return FixStatus{}, ErrDependency
	}
	return *f, nil
}

// Only a completed linked fix whose original report still needs a recheck
// supplies a new assignment. An active reviewer can still report directly.
func reviewDue(q queryer, decision string) (string, error) {
	var job string
	err := q.QueryRow(`SELECT r.job FROM finding_decisions d JOIN review_reports r ON r.revision=d.report
 WHERE d.revision=?`, decision).Scan(&job)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrStale
	}
	if err != nil {
		return "", err
	}
	f, err := fixStatus(q, decision)
	if err != nil {
		return "", err
	}
	if f == nil || f.IntegratedVersion == "" {
		return "", ErrDependency
	}
	if f.Recheck != nil {
		return "", ErrReserved
	}
	return job, nil
}

func (t TurnTarget) ReviewKind() string {
	kind, _, _ := strings.Cut(t.Job, ":")
	return kind
}

func (s *Store) RecheckTarget(decision string) (TurnTarget, error) {
	job, err := reviewDue(s.db, decision)
	if err != nil {
		return TurnTarget{}, err
	}
	return turnTarget(s.db, job, decision)
}

func (s *Store) TakeRecheck(t TurnTarget, evidence string) (Reservation, error) {
	err := s.change(func(tx *sql.Tx) error {
		job, err := reviewDue(tx, t.Request)
		if err != nil {
			return err
		}
		if job != t.Job {
			return ErrStale
		}
		return t.reserve(tx, evidence)
	})
	if err != nil {
		return Reservation{}, err
	}
	return t.reservation(evidence), nil
}

// ReviewFix supplies the linked order, including the condition agreed before
// implementation. Integration separately verifies and fetches its version.
func (s *Store) ReviewFix(actor project.Session, decision string) (Order, string, error) {
	f, err := recheckTarget(s.db, actor, decision)
	if err != nil {
		return Order{}, "", err
	}
	var raw string
	if err = s.db.QueryRow(`SELECT details FROM tickets WHERE ticket=?`, f.Ticket).Scan(&raw); err != nil {
		return Order{}, "", err
	}
	var order Order
	if err = json.Unmarshal([]byte(raw), &order); err != nil {
		return Order{}, "", err
	}
	return order, f.IntegratedVersion, nil
}

func (s *Store) RecordRecheck(actor project.Session, report Recheck) (RecheckReceipt, error) {
	if !completeRefs(report.Decision, report.IntegratedVersion, report.ConditionEvidence, report.AffectedBehavior) || (report.Result != "met" && report.Result != "unresolved") {
		return RecheckReceipt{}, errors.New("recheck requires the decision, version, result, condition evidence and directly affected behavior")
	}
	if _, err := recheckTarget(s.db, actor, report.Decision); err != nil {
		return RecheckReceipt{}, err
	}
	data, err := json.Marshal(report)
	if err != nil {
		return RecheckReceipt{}, err
	}
	ref, err := s.project.Retain(string(data))
	if err != nil {
		return RecheckReceipt{}, err
	}
	var r RecheckReceipt
	err = s.change(func(tx *sql.Tx) error {
		f, err := recheckTarget(tx, actor, report.Decision)
		if err != nil {
			return err
		}
		if f.IntegratedVersion != report.IntegratedVersion {
			return ErrStale
		}
		if f.Recheck != nil {
			if f.Recheck.Revision != ref {
				return ErrChanged
			}
			r = *f.Recheck
			return nil
		}
		r = RecheckReceipt{ref, report.Result, now()}
		_, err = tx.Exec(`INSERT INTO finding_rechecks(decision,revision,result,recorded) VALUES(?,?,?,?)`, report.Decision, ref, r.Result, r.Recorded)
		return err
	})
	if err != nil {
		return RecheckReceipt{}, err
	}
	return r, nil
}
