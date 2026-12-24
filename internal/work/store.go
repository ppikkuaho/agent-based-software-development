// Package work owns release, admission and outcomes. Only short local
// operations run under its write transaction; never Git, a check or an agent.
package work

import (
	"database/sql"
	"errors"
	"fmt"
	"hash/crc32"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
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
	return ownStore(p, db, create)
}

// ownStore closes the database if it is not this project's.
func ownStore(p project.Project, db *sql.DB, current bool) (*Store, error) {
	if current {
		if err := upgrade(db); err != nil {
			db.Close()
			return nil, err
		}
	}
	var home, id string
	err := db.QueryRow(`SELECT manager_home,manager_id FROM authority`).Scan(&home, &id)
	if err == nil && (p.Manager.Home != home || p.Manager.ID != id) {
		err = errors.New("production belongs to another manager")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		db.Close()
		return nil, err
	}
	return &Store{db, p}, nil
}

const definitions = schema + messageSchema + acceptanceSchema + entrySchema + directionSchema + launchSchema + architectureSchema + proposalSchema + planningSchema + designReturnSchema + plannerSchema + planSchema + sharedSchema + detailSchema + waitSchema + allowanceSchema + normalSchema + startedSchema + reviewSchema + findingSchema + fixSchema + recheckSchema + designStartsSchema

const columns = `SELECT m.name||'.'||c.name FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type='table'`

// upgrade brings a store to this build's definitions, once per build. Views
// hold no data and are made anew. A build that needs another column has to add
// it here itself. If that was forgotten, the store stays as it was and does not
// open, instead of failing later in the middle of the work.
func upgrade(db *sql.DB) error {
	want := int64(crc32.ChecksumIEEE([]byte(definitions)) >> 1)
	var have int64
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&have); err != nil || have == want {
		return err
	}
	fresh, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		return err
	}
	defer fresh.Close()
	fresh.SetMaxOpenConns(1)
	if _, err = fresh.Exec(definitions); err != nil {
		return err
	}
	needed, err := strs(fresh, columns)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	views, err := strs(tx, `SELECT name FROM sqlite_master WHERE type='view'`)
	if err != nil {
		return err
	}
	for _, view := range views {
		if _, err = tx.Exec(`DROP VIEW "` + view + `"`); err != nil {
			return err
		}
	}
	if err = ensureDesignStarts(tx); err != nil {
		return err
	}
	if _, err = tx.Exec(definitions); err != nil {
		return err
	}
	present, err := strs(tx, columns)
	if err != nil {
		return err
	}
	needed = slices.DeleteFunc(needed, func(c string) bool { return slices.Contains(present, c) })
	if len(needed) != 0 {
		return fmt.Errorf("this build needs %s, which this project's store does not have; the store was not changed", strings.Join(needed, ", "))
	}
	if _, err = tx.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, want)); err != nil {
		return err
	}
	return tx.Commit()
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
