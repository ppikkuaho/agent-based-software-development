package work

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/mattn/go-sqlite3"
	"gui2/internal/project"
)

// Snapshot returns a private copy of the project's records as they are now, for
// asking questions. The project's own database is only read, also if an older
// build made it: the copy is what is brought to this build's definitions.
//
// The copy is in this process's memory. Nobody else can read it, and it is gone
// with Close or with the process, however that ends. Nothing recorded in it
// reaches the project. Material that a question refers to is still read from
// the project's folder, so do not ask it to retain any.
//
// A project before production has no database. Its snapshot has no entry, and
// asking creates nothing.
func Snapshot(p project.Project) (*Store, error) {
	dir, err := p.ExistingOperations()
	file := filepath.Join(dir, "work.sqlite")
	if err == nil {
		_, err = os.Stat(file)
	}
	exists := err == nil
	if !exists && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return nil, err
	}
	copied := fmt.Sprintf("file:/snapshot-%x?vfs=memdb", id)
	db, err := sql.Open("sqlite3", copied+"&_txlock=immediate&_foreign_keys=on")
	if err != nil {
		return nil, err
	}
	// The copy lasts as long as a connection to it is open.
	if err = db.Ping(); err == nil && exists {
		err = copyRecords(file, copied)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("read the project's records: %w", err)
	}
	s, err := ownStore(p, db, true)
	if err != nil {
		return nil, err
	}
	if err = s.ensurePlanWaits(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// copyRecords waits for a process that is just recording something. That takes
// milliseconds, and so does the copy, during which nothing can be recorded.
func copyRecords(file, to string) error {
	u := url.URL{Scheme: "file", Path: file, RawQuery: "mode=ro&_busy_timeout=0"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	// SQLite's own waiting looks every 100 ms. If others record one thing after
	// the other on a slow disk, it can miss each short moment between them.
	var failed sqlite3.Error
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		_, err = db.Exec(`VACUUM INTO ?`, to)
		if !errors.As(err, &failed) || failed.Code != sqlite3.ErrBusy || time.Now().After(end) {
			break
		}
	}
	if errors.As(err, &failed) && failed.Code == sqlite3.ErrReadonly {
		return fmt.Errorf("a process was stopped while it was recording something, and the next command that records repairs that, for example gui2 continue: %w", err)
	}
	return err
}
