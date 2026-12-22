// Package work owns release, admission and outcomes. Only short local
// operations run under its write transaction; never Git, a check or an agent.
package work

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"gui2/internal/project"
)

type Store struct {
	db      *sql.DB
	project project.Project
}

const schema = `
CREATE TABLE IF NOT EXISTS authority (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), manager_home TEXT NOT NULL, manager_id TEXT NOT NULL,
 decision TEXT NOT NULL, slots INTEGER NOT NULL CHECK(slots>=0), paused INTEGER NOT NULL DEFAULT 0
);
-- One pause per project, even without any prepared ticket allowance.
-- The old authority.paused column is an upgrade input only. Never replace
-- the current control when an existing store is reopened.
CREATE TABLE IF NOT EXISTS project_control (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), paused INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO project_control(singleton,paused) SELECT singleton,paused FROM authority;
INSERT OR IGNORE INTO project_control(singleton) VALUES(1);
CREATE TABLE IF NOT EXISTS releases (
 stage TEXT NOT NULL, revision TEXT NOT NULL, review TEXT NOT NULL, previous TEXT NOT NULL,
 PRIMARY KEY(stage,revision), UNIQUE(stage,previous)
);
CREATE TABLE IF NOT EXISTS tickets (
 ticket TEXT PRIMARY KEY, stage TEXT NOT NULL, revision TEXT NOT NULL, details TEXT NOT NULL,
 completed TEXT, FOREIGN KEY(stage,revision) REFERENCES releases(stage,revision)
);
CREATE TABLE IF NOT EXISTS attempts (
 ticket TEXT NOT NULL REFERENCES tickets(ticket), attempt INTEGER NOT NULL,
 started TEXT NOT NULL, submission TEXT, submitted TEXT, PRIMARY KEY(ticket,attempt)
);
CREATE TABLE IF NOT EXISTS targets (
 ticket TEXT NOT NULL, attempt INTEGER NOT NULL, root TEXT NOT NULL, base TEXT NOT NULL,
 home TEXT NOT NULL, session TEXT NOT NULL, PRIMARY KEY(ticket,attempt),
 FOREIGN KEY(ticket,attempt) REFERENCES attempts(ticket,attempt)
);
CREATE TABLE IF NOT EXISTS landings (
 ticket TEXT NOT NULL, attempt INTEGER NOT NULL, stream TEXT NOT NULL UNIQUE,
 started TEXT NOT NULL, observation TEXT, observed TEXT, cause TEXT,
 PRIMARY KEY(ticket,attempt), FOREIGN KEY(ticket,attempt) REFERENCES attempts(ticket,attempt)
);
CREATE TABLE IF NOT EXISTS completions (
 ticket TEXT PRIMARY KEY NOT NULL, attempt INTEGER NOT NULL, home TEXT NOT NULL, session TEXT NOT NULL,
 recorded TEXT NOT NULL, FOREIGN KEY(ticket,attempt) REFERENCES landings(ticket,attempt)
);
CREATE TABLE IF NOT EXISTS investigations (
 ticket TEXT NOT NULL, attempt INTEGER NOT NULL, home TEXT NOT NULL, session TEXT NOT NULL,
 recorded TEXT NOT NULL, PRIMARY KEY(ticket,attempt),
 FOREIGN KEY(ticket,attempt) REFERENCES landings(ticket,attempt)
);`

func Open(p project.Project) (*Store, error) {
	dir, err := p.Operations()
	if err != nil {
		return nil, err
	}
	return openStore(p, dir, true)
}

func openStore(p project.Project, dir string, create bool) (*Store, error) {
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "work.sqlite"), RawQuery: "_txlock=immediate&_foreign_keys=on"}
	if !create {
		u.RawQuery = "mode=ro"
	}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	if create {
		if _, err = db.Exec(schema + questionsSchema + contactSchema + acceptanceSchema + entrySchema + launchSchema + architectureSchema + proposalSchema + planningSchema + designReturnSchema + plannerSchema + planSchema + plannerRecallSchema + sharedSchema + detailSchema + waitSchema + allowanceSchema + normalSchema + reviewSchema + findingSchema + fixSchema + recheckSchema); err != nil {
			db.Close()
			return nil, err
		}
	}
	var home, id string
	err = db.QueryRow(`SELECT manager_home,manager_id FROM authority`).Scan(&home, &id)
	if err == nil && (p.Manager.Home != home || p.Manager.ID != id) {
		err = errors.New("production belongs to another manager")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		db.Close()
		return nil, err
	}
	store := &Store{db, p}
	if create {
		if err = store.change(ensureDesignStarts); err != nil {
			db.Close()
			return nil, err
		}
	}
	return store, nil
}

func (s *Store) Workspace() string { return s.project.Workspace }

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) change(apply func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := apply(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func now() string { return time.Now().Format(time.RFC3339Nano) }
