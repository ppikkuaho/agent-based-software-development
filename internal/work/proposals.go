package work

import (
	"database/sql"
	"encoding/json"
	"errors"

	"gui2/internal/project"
)

// A comparison belongs to the existing architecture job. Its two references
// identify independent calls, not new architecture jobs or designer slots.
type ProposalPair struct {
	Parent, Key, Material, First, Second string
}

type ProposalInputs struct{ Brief, Inputs string }

const proposalSchema = `
CREATE TABLE IF NOT EXISTS interface_comparisons (
 parent TEXT NOT NULL, name TEXT NOT NULL, material TEXT NOT NULL,
 first_call TEXT NOT NULL UNIQUE, second_call TEXT NOT NULL UNIQUE,
 recorded TEXT NOT NULL, PRIMARY KEY(parent,name)
);`

func pair(q queryer, parent, key string) (ProposalPair, error) {
	p := ProposalPair{Parent: parent, Key: key}
	err := q.QueryRow(`SELECT material,first_call,second_call FROM interface_comparisons WHERE parent=? AND name=?`, parent, key).Scan(&p.Material, &p.First, &p.Second)
	return p, err
}

// PrepareProposals retains one immutable input for both destinations. A
// changed comparison needs its own key, even if neither call has started.
func (s *Store) PrepareProposals(actor project.Session, parent, key string, in ProposalInputs) (ProposalPair, error) {
	if err := architect(s.db, s.project.Manager, actor, parent); err != nil {
		return ProposalPair{}, err
	}
	if !completeRefs(key, in.Brief, in.Inputs) {
		return ProposalPair{}, errors.New("comparison key, brief and common inputs required")
	}
	data, err := json.Marshal(in)
	if err != nil {
		return ProposalPair{}, err
	}
	material, err := s.project.Retain(string(data))
	if err != nil {
		return ProposalPair{}, err
	}
	var result ProposalPair
	err = s.change(func(tx *sql.Tx) error {
		if err := architect(tx, s.project.Manager, actor, parent); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO interface_comparisons(parent,name,material,first_call,second_call,recorded)
		 VALUES(?,?,?,'proposal-a-'||lower(hex(randomblob(16))),'proposal-b-'||lower(hex(randomblob(16))),?)
		 ON CONFLICT(parent,name) DO NOTHING`, parent, key, material, now())
		if err != nil {
			return err
		}
		result, err = pair(tx, parent, key)
		if err == nil && result.Material != material {
			return ErrChanged
		}
		return err
	})
	if err != nil {
		return ProposalPair{}, err
	}
	return result, nil
}

// ProposalCall is prepared from the retained bytes, not a second copy supplied
// by the caller. Only the matching architect may reserve it at process start.
type ProposalCall struct {
	pair  ProposalPair
	actor project.Session
	ref   string
	input ProposalInputs
}

func (c ProposalCall) Inputs() ProposalInputs { return c.input }

func (s *Store) Proposal(actor project.Session, parent, key, ref string) (ProposalCall, error) {
	if err := architect(s.db, s.project.Manager, actor, parent); err != nil {
		return ProposalCall{}, err
	}
	p, err := pair(s.db, parent, key)
	if err != nil {
		return ProposalCall{}, err
	}
	if ref != p.First && ref != p.Second {
		return ProposalCall{}, ErrAttempt
	}
	text, err := s.project.Revision(p.Material)
	if err != nil {
		return ProposalCall{}, err
	}
	c := ProposalCall{pair: p, actor: actor, ref: ref}
	if err = json.Unmarshal([]byte(text), &c.input); err != nil {
		return ProposalCall{}, err
	}
	return c, nil
}

func (s *Store) checkProposal(tx *sql.Tx, c ProposalCall) error {
	if err := architect(tx, s.project.Manager, c.actor, c.pair.Parent); err != nil {
		return err
	}
	p, err := pair(tx, c.pair.Parent, c.pair.Key)
	if err != nil {
		return err
	}
	if p != c.pair || (c.ref != p.First && c.ref != p.Second) {
		return ErrAttempt
	}
	return nil
}

func (s *Store) ReserveProposal(c ProposalCall, evidence string) (Reservation, error) {
	return s.reserveLaunch(c.ref, evidence, func(tx *sql.Tx) error { return s.checkProposal(tx, c) })
}

func (s *Store) ProposalTarget(c ProposalCall, request string) (TurnTarget, error) {
	if !completeRefs(request) {
		return TurnTarget{}, ErrChanged
	}
	return turnTarget(s.db, c.ref, request)
}

func (s *Store) TakeProposalTurn(c ProposalCall, t TurnTarget, evidence string) (Reservation, error) {
	if t.Job != c.ref {
		return Reservation{}, ErrAttempt
	}
	err := s.change(func(tx *sql.Tx) error {
		if err := s.checkProposal(tx, c); err != nil {
			return err
		}
		return t.reserve(tx, evidence)
	})
	if err != nil {
		return Reservation{}, err
	}
	return t.reservation(evidence), nil
}

func proposalPairs(tx *sql.Tx) ([]ProposalPair, error) {
	rows, err := tx.Query(`SELECT parent,name,material,first_call,second_call FROM interface_comparisons ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pairs []ProposalPair
	for rows.Next() {
		var p ProposalPair
		if err = rows.Scan(&p.Parent, &p.Key, &p.Material, &p.First, &p.Second); err != nil {
			return nil, err
		}
		pairs = append(pairs, p)
	}
	return pairs, rows.Err()
}

type ProposalLaunch struct {
	Launch
	FollowUp *Turn `json:",omitempty"`
}

// ProposalLaunches returns the latest reservation of each call, including
// definite non-starts. An unclaimed call has only its job identity.
func ProposalLaunches(p project.Project, key string) ([2]ProposalLaunch, error) {
	var calls [2]ProposalLaunch
	dir, err := p.ExistingOperations()
	if err != nil {
		return calls, err
	}
	s, err := openStore(p, dir, false)
	if err != nil {
		return calls, err
	}
	defer s.Close()
	tx, err := s.db.Begin()
	if err != nil {
		return calls, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`SELECT first_call,second_call FROM interface_comparisons c JOIN production_entry e ON c.parent=e.architecture WHERE c.name=?`, key).Scan(&calls[0].Job, &calls[1].Job)
	if errors.Is(err, sql.ErrNoRows) {
		return calls, errors.New("unknown interface comparison")
	}
	if err != nil {
		return calls, err
	}
	for i := range calls {
		l := &calls[i].Launch
		err = scanLaunch(tx.QueryRow(launchQuery+` WHERE job=? ORDER BY rowid DESC LIMIT 1`, l.Job), l)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return calls, err
		}
	}
	tables, err := existingTables(tx)
	if err != nil {
		return calls, err
	}
	if tables["role_turns"] {
		for i := range calls {
			var t Turn
			t.Job = calls[i].Job
			err = tx.QueryRow(`SELECT request,evidence,reserved,coalesce(confirmed,'') FROM role_turns WHERE launch=? AND not_started IS NULL ORDER BY rowid DESC LIMIT 1`, calls[i].Evidence).Scan(&t.Request, &t.Evidence, &t.Reserved, &t.Confirmed)
			if err == nil {
				calls[i].FollowUp = &t
			} else if !errors.Is(err, sql.ErrNoRows) {
				return calls, err
			}
		}
	}
	return calls, nil
}
