// Package work owns release, admission and outcomes. Only short local
// operations run under its write transaction; never Git, a check or an agent.
package work

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mattn/go-sqlite3"
	"gui2/internal/project"
)

type Store struct {
	db      *sql.DB
	project project.Project
	copied  bool // It is a snapshot, which nobody else asks.
}

const schema = `
CREATE TABLE IF NOT EXISTS project_control (
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), paused INTEGER NOT NULL DEFAULT 0
);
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

func Open(p project.Project) (s *Store, err error) {
	defer func() { err = nameFullDisk(p, err) }()
	dir, err := p.Operations()
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "work.sqlite"), RawQuery: "_txlock=immediate&_foreign_keys=on"}
	db, err := sql.Open(driverName, u.String())
	if err != nil {
		return nil, err
	}
	return ownStore(p, db)
}

// ownStore closes the database if it is not this project's.
func ownStore(p project.Project, db *sql.DB) (*Store, error) {
	if err := gain(db); err != nil {
		db.Close()
		return nil, err
	}
	var home, id string
	err := db.QueryRow(`SELECT manager_home,manager_id FROM production_entry`).Scan(&home, &id)
	if err == nil && (p.Manager.Home != home || p.Manager.ID != id) {
		err = errors.New("production belongs to another manager")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		db.Close()
		return nil, err
	}
	return &Store{db: db, project: p}, nil
}

const definitions = schema + mergeSchema + trialSchema + messageSchema + acceptanceSchema + entrySchema + directionSchema + launchSchema + architectureSchema + proposalSchema + planningSchema + designReturnSchema + plannerSchema + planSchema + sharedSchema + detailSchema + waitSchema + allowanceSchema + productionChangeSchema + normalSchema + startedSchema + firstSchema + reviewSchema + findingSchema + fixSchema + recheckSchema + designStartsSchema

// Two builds can use the same records at the same time, so they only gain. An
// existing table changes only by a new column that may be empty or has a
// default, because the other build writes rows without it. A new unique index or
// a tighter condition on an existing table is a changed meaning, and gets a new
// table. Views hold no data. Each connection makes its own as temporary ones,
// which win over one of the same name that another build left in the file.

const driverName = "gui2-records"

func init() {
	sql.Register(driverName, &sqlite3.SQLiteDriver{ConnectHook: func(c *sqlite3.SQLiteConn) error {
		empty, err := needed()
		if err != nil {
			return err
		}
		views, err := strs(empty, `SELECT replace(sql,'CREATE VIEW','CREATE TEMP VIEW') FROM sqlite_temp_master WHERE type='view'`)
		if err == nil {
			_, err = c.Exec(strings.Join(views, ";\n"), nil)
		}
		return err
	}})
}

// needed is an empty database with everything this build defines.
var needed = sync.OnceValues(func() (*sql.DB, error) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err == nil {
		db.SetMaxOpenConns(1)
		_, err = db.Exec(definitions)
	}
	return db, err
})

// present names each table and index, and each column as table.column.
const present = `SELECT name FROM sqlite_master WHERE type IN ('table','index') AND sql IS NOT NULL
 UNION ALL SELECT m.name||'.'||c.name FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type='table'`

// gain adds what this build needs and the store does not have. Otherwise it
// writes nothing and takes no write lock: whoever waits for a change would never
// rest.
func gain(db *sql.DB) error {
	empty, err := needed()
	if err != nil {
		return err
	}
	parts, err := strs(empty, present)
	if err != nil {
		return err
	}
	if have, err := strs(db, present); err != nil || len(without(parts, have)) == 0 {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	have, err := strs(tx, present) // Another process may have added it meanwhile.
	if err != nil {
		return err
	}
	for _, part := range without(parts, have) {
		table, column, ok := strings.Cut(part, ".")
		if !ok || !slices.Contains(have, table) {
			continue // The definitions make it.
		}
		var made string
		var required bool // SQLite itself refuses such a column only if the table has rows.
		if err = empty.QueryRow(`SELECT m.sql,c."notnull" AND c.dflt_value IS NULL FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.name=? AND c.name=?`, table, column).Scan(&made, &required); err != nil {
			return err
		}
		if required {
			return fmt.Errorf("%s needs a default or may be empty, because another build writes rows without it", part)
		}
		if _, err = tx.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + columnDefinition(made, column)); err != nil {
			return fmt.Errorf("add %s to the records: %w", part, err)
		}
	}
	if _, err = tx.Exec(definitions); err != nil {
		return err
	}
	return tx.Commit()
}

func without(all, some []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return slices.Contains(some, s) })
}

// columnDefinition is the column's part of a CREATE TABLE statement.
func columnDefinition(table, column string) string {
	from, depth := strings.Index(table, "(")+1, 0
	for i := from; i < len(table); i++ {
		switch c := table[i]; {
		case c == '(':
			depth++
		case depth > 0:
			if c == ')' {
				depth--
			}
		case c == ',' || c == ')':
			if words := strings.Fields(table[from:i]); words[0] == column {
				return table[from:i]
			}
			from = i + 1
		}
	}
	return ""
}

func (s *Store) Close() error { return s.db.Close() }

// asking begins a question that goes through many records. On the records
// themselves each transaction takes the one place of who records, also if it only
// asks, and some questions need half a second: everybody else waits, and after
// five seconds is refused. So it is asked of a copy, which goes with the transaction.
func (s *Store) asking() (*sql.Tx, error) {
	if s.copied {
		return s.db.Begin()
	}
	c, err := Snapshot(s.project)
	if err != nil {
		return nil, err
	}
	defer c.Close() // The transaction keeps the one connection it has, and with it the copy.
	return c.db.Begin()
}

func (s *Store) change(apply func(*sql.Tx) error) (err error) {
	defer func() { err = nameFullDisk(s.project, err) }()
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

// nameFullDisk puts a full disk before the reason that SQLite or the system
// gives, which can be that there is no such file. Any other error is a refusal.
// Only writing shows it: a full APFS volume still reports free space, the more
// the larger it is.
func nameFullDisk(p project.Project, err error) error {
	var records sqlite3.Error
	var system syscall.Errno
	if !errors.As(err, &records) && !errors.As(err, &system) {
		return err
	}
	dir, unknown := p.ExistingOperations()
	if unknown != nil {
		return err
	}
	f, tried := os.CreateTemp(dir, "space-")
	if tried == nil {
		defer os.Remove(f.Name())
		_, tried = f.Write(make([]byte, 64<<10))
		tried = errors.Join(tried, f.Sync(), f.Close()) // The space may be assigned only here.
	}
	if errors.Is(tried, syscall.ENOSPC) {
		return fmt.Errorf("the disk is full: %w", err)
	}
	return err
}

func now() string { return time.Now().Format(time.RFC3339Nano) }
