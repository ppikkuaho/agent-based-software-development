package work

import "database/sql"

type launchClaim struct {
	Attempt
	started string
}

// WorkerNotStarted undoes only the assignment created by this invocation.
// Execution holds the lock and has positive knowledge that no process ran.
// There is deliberately no command to do this from inspection or on timeout.
func (s *Store) WorkerNotStarted(a Assignment) error {
	claim := a.launch
	if claim == nil || claim.Attempt != a.Attempt || claim.started != a.Started {
		return ErrAttempt
	}
	return s.change(func(tx *sql.Tx) error {
		// Correct copies the previous target before resuming the worker. A
		// fresh attempt has no target until a process actually identifies itself.
		if a.Number > 1 {
			if _, err := tx.Exec(`DELETE FROM targets WHERE ticket=? AND attempt=?`, a.Ticket, a.Number); err != nil {
				return err
			}
		}
		res, err := tx.Exec(`DELETE FROM attempts WHERE ticket=? AND attempt=? AND started=? AND submission IS NULL`, a.Ticket, a.Number, a.Started)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrAttempt
		}
		if a.Number > 1 {
			return nil
		}
		return unbindNormal(tx, a.Ticket)
	})
}

// Undo the normal-order materialization in bind. The immutable plans and
// detail stay intact. Another ticket may already share a release.
func unbindNormal(tx *sql.Tx, ticket string) error {
	var planned bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM normal_claims WHERE ticket=?)`, ticket).Scan(&planned); err != nil || !planned {
		return err
	}
	rows, err := tx.Query(`SELECT release_key FROM normal_coverage WHERE ticket=?`, ticket)
	if err != nil {
		return err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return err
		}
		keys = append(keys, key)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, query := range []string{`DELETE FROM normal_coverage WHERE ticket=?`, `DELETE FROM normal_claims WHERE ticket=?`, `DELETE FROM tickets WHERE ticket=?`} {
		if _, err = tx.Exec(query, ticket); err != nil {
			return err
		}
	}
	for _, key := range keys {
		if _, err = tx.Exec(`DELETE FROM releases WHERE stage=? AND NOT EXISTS(SELECT 1 FROM normal_coverage WHERE release_key=?)`, key, key); err != nil {
			return err
		}
	}
	return nil
}
