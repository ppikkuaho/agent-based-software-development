package work

import (
	"database/sql"
	"encoding/json"
)

// Landing is how an attempt got to main, or did not.
type Landing struct {
	Receipt
	Observation *Observation
}

type Observation struct {
	Base, QueueID, Combined, Evidence string
	Failure                           string // of an earlier build, whose merge queue recorded a refusal too
}

func landing(q queryer, a Attempt) (Landing, error) {
	r, err := receipt(q, a)
	if err != nil {
		return Landing{}, err
	}
	if r == nil {
		return Landing{}, ErrAttempt
	}
	l := Landing{Receipt: *r}
	var data sql.NullString
	err = q.QueryRow(`SELECT observation FROM landings WHERE ticket=? AND attempt=?`, a.Ticket, a.Number).Scan(&data)
	if err != nil {
		return Landing{}, err
	}
	if data.Valid {
		if err = json.Unmarshal([]byte(data.String), &l.Observation); err != nil {
			return Landing{}, err
		}
	}
	return l, nil
}

func complete(tx *sql.Tx, a Attempt, evidence string) error {
	if _, err := tx.Exec(`UPDATE tickets SET completed=? WHERE ticket=?`, evidence, a.Ticket); err != nil {
		return err
	}
	// The session is that of whoever confirmed a merge by hand, in earlier builds.
	_, err := tx.Exec(`INSERT INTO completions(ticket,attempt,home,session,recorded) VALUES(?,?,'','',?)`, a.Ticket, a.Number, now())
	return err
}
