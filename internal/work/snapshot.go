package work

import (
	"context"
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
// asking questions. The project's own database is only read, also if another
// build made it: what this build needs and it does not have is added to the copy.
//
// The copy is in this process's memory. Nobody else can read it, and it is gone
// with Close or with the process, however that ends. Nothing recorded in it
// reaches the project. Material that a question refers to is still read from
// the project's folder, so do not ask it to retain any.
//
// A project before production has no database. Its snapshot has no entry, and
// asking creates nothing. The settings are recorded right after the entry, so
// where they are and no entry is, the records were lost.
func Snapshot(p project.Project) (s *Store, err error) {
	defer func() { err = nameFullDisk(p, err) }()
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
	db, err := sql.Open(driverName, fmt.Sprintf("file:/snapshot-%x?vfs=memdb&_txlock=immediate&_foreign_keys=on", id))
	if err != nil {
		return nil, err
	}
	// The copy lasts as long as a connection to it is open.
	if err = db.Ping(); err == nil && exists {
		err = copyRecords(file, db)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("read the project's records: %w", err)
	}
	s, err = ownStore(p, db)
	if err != nil {
		return nil, err
	}
	s.copied = true
	_, err = os.Stat(filepath.Join(dir, "settings.json"))
	if dir == "" {
		err = os.ErrNotExist
	}
	if err == nil {
		var begun bool
		if err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM production_entry)`).Scan(&begun); err == nil && !begun {
			err = fmt.Errorf("production has begun, but its records are missing from %s", file)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// asked asks one question of a snapshot.
func asked[T any](p project.Project, question func(*Store) (T, error)) (T, error) {
	s, err := Snapshot(p)
	if err != nil {
		var none T
		return none, err
	}
	defer s.Close()
	return question(s)
}

// copyRecords waits for a process that is just recording something. That takes
// milliseconds, and so does the copy, during which nothing can be recorded.
//
// SQLite's own waiting looks every 100 ms. If others record one thing after the
// other on a slow disk, it misses each short moment between them. VACUUM INTO
// needs several such moments for one copy, a backup one.
func copyRecords(file string, to *sql.DB) error {
	u := url.URL{Scheme: "file", Path: file, RawQuery: "mode=ro&_busy_timeout=0"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // Opening one again would need another such moment.
	var failed sqlite3.Error
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		err = backup(db, to)
		if !errors.As(err, &failed) || failed.Code != sqlite3.ErrBusy || time.Now().After(end) {
			break
		}
	}
	if errors.As(err, &failed) && failed.Code == sqlite3.ErrReadonly {
		return fmt.Errorf("a process was stopped while it was recording something, and the next command that records repairs that, for example gui2 continue: %w", err)
	}
	return err
}

func backup(from, to *sql.DB) error {
	source, err := from.Conn(context.Background())
	if err != nil {
		return err
	}
	defer source.Close()
	dest, err := to.Conn(context.Background())
	if err != nil {
		return err
	}
	defer dest.Close()
	return source.Raw(func(source any) error {
		return dest.Raw(func(dest any) error {
			b, err := dest.(*sqlite3.SQLiteConn).Backup("main", source.(*sqlite3.SQLiteConn), "main")
			if err != nil {
				return err
			}
			done, err := b.Step(-1)
			err = errors.Join(err, b.Finish())
			if err == nil && !done { // The binding reports a busy source this way.
				err = sqlite3.Error{Code: sqlite3.ErrBusy}
			}
			return err
		})
	})
}
