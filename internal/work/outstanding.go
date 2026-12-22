package work

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"gui2/internal/project"
)

// Outstanding is a read of the latest attempt of each unfinished ticket,
// never another mutable board. A missing target means a start is uncertain.
type Outstanding struct {
	WaitingFor  string   `json:",omitempty"`
	Unconfirmed []string `json:",omitempty"`
	Attempt
	Started     string
	Target      *Target      `json:",omitempty"`
	Receipt     *Receipt     `json:",omitempty"`
	Stream      string       `json:",omitempty"`
	Observation *Observation `json:",omitempty"`
}

type Inventory struct {
	Architecture       *ArchitectureView `json:",omitempty"`
	Launches           []Launch          `json:",omitempty"`
	Entry              *Entry            `json:",omitempty"` // Separate from prepared-delivery authority below.
	Authorized, Paused bool
	Slots              *int
	Attempts           []Outstanding
}

// Inspect must also work before the first production operation. It never
// creates authority, repairs a missing target, or reissues an external call.
func Inspect(p project.Project) (Inventory, error) {
	var inv Inventory
	dir, err := p.ExistingOperations()
	if err == nil {
		_, err = os.Stat(filepath.Join(dir, "work.sqlite"))
	}
	if errors.Is(err, os.ErrNotExist) {
		return inv, nil
	}
	if err != nil {
		return inv, err
	}
	s, err := openStore(p, dir, false)
	if err != nil {
		return inv, err
	}
	defer s.Close()
	tx, err := s.db.Begin()
	if err != nil {
		return inv, err
	}
	defer tx.Rollback()
	var hasEntry, hasControl bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='production_entry'), EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='project_control')`).Scan(&hasEntry, &hasControl); err != nil {
		return inv, err
	}
	if hasEntry {
		inv.Entry, err = entry(tx, p.Manager)
		if err != nil {
			return inv, err
		}
	}
	if inv.Entry != nil {
		var hasLaunches, hasArchitecture bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='initial_launches'), EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='architecture_offers')`).Scan(&hasLaunches, &hasArchitecture); err != nil {
			return inv, err
		}
		if hasArchitecture {
			revision, err := currentArchitecture(tx)
			if err != nil {
				return inv, err
			}
			if revision != "" {
				v, err := architecture(tx, revision)
				if err != nil {
					return inv, err
				}
				inv.Architecture = &v
			}
		}
		if hasLaunches {
			inv.Launches, err = launches(tx)
			if err != nil {
				return inv, err
			}
		}
	}
	if hasControl {
		err = tx.QueryRow(`SELECT project_control.paused,slots FROM project_control LEFT JOIN authority USING(singleton)`).Scan(&inv.Paused, &inv.Slots)
	} else {
		err = tx.QueryRow(`SELECT paused,slots FROM authority`).Scan(&inv.Paused, &inv.Slots)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return inv, nil
	}
	if err != nil {
		return inv, err
	}
	inv.Authorized = inv.Slots != nil
	// Inspection may precede the first writable open after an upgrade. Do
	// not migrate an old database just to find its outstanding submission.
	var hasLandings, hasQuestions bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='landings'), EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='questions')`).Scan(&hasLandings, &hasQuestions); err != nil {
		return inv, err
	}
	rows, err := tx.Query(`SELECT a.ticket,a.attempt,a.started,t.root,t.base,t.home,t.session
	FROM attempts a JOIN tickets USING(ticket) LEFT JOIN targets t USING(ticket,attempt)
	WHERE completed IS NULL AND a.attempt=(SELECT MAX(attempt) FROM attempts WHERE ticket=a.ticket) ORDER BY a.ticket`)
	if err != nil {
		return inv, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Outstanding
		var root, base, home, id sql.NullString
		if err = rows.Scan(&item.Ticket, &item.Number, &item.Started, &root, &base, &home, &id); err != nil {
			return inv, err
		}
		if root.Valid {
			item.Target = &Target{Attempt: item.Attempt, Root: root.String, Base: base.String, Session: project.Session{Home: home.String, ID: id.String}}
		}
		item.Receipt, err = receipt(tx, item.Attempt)
		if err != nil {
			return inv, err
		}
		if item.Receipt != nil && hasLandings {
			l, e := landing(tx, item.Attempt)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return inv, e
			}
			item.Stream, item.Observation = l.Stream, l.Observation
		}
		if hasQuestions {
			pending, e := waiting(tx, item.Attempt)
			if e != nil {
				return inv, e
			}
			if pending != nil {
				item.WaitingFor = pending.Key
			}
			unconfirmed, e := tx.Query(`SELECT key FROM questions WHERE ticket=? AND attempt=? AND issued IS NOT NULL AND delivered IS NULL`, item.Ticket, item.Number)
			if e != nil {
				return inv, e
			}
			for unconfirmed.Next() {
				var key string
				if e = unconfirmed.Scan(&key); e != nil {
					unconfirmed.Close()
					return inv, e
				}
				item.Unconfirmed = append(item.Unconfirmed, key)
			}
			if e = unconfirmed.Close(); e != nil {
				return inv, e
			}
		}
		inv.Attempts = append(inv.Attempts, item)
	}
	return inv, rows.Err()
}
