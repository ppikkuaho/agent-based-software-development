package work

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
)

// GUI 2 is used to change GUI 2, so a newer build regularly opens the store of
// a running project. A view that keeps its old definition gives wrong answers
// without an error, and a missing column fails in the middle of the work.
func TestNewerBuildOpensAnExistingStore(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	must(os.Mkdir(filepath.Join(root, "project"), 0700))
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "test", filepath.Join(root, "project"))
	must(err)
	open := func() error {
		s, err := Open(p)
		if err == nil {
			err = s.Close()
		}
		return err
	}
	must(open())
	dir, err := p.Operations()
	must(err)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "work.sqlite"))
	must(err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	number := func(query string) (n int64) {
		t.Helper()
		must(db.QueryRow(query).Scan(&n))
		return n
	}

	// Opening with the same build records nothing. Whoever waits for a change
	// would otherwise never rest.
	before := number(`PRAGMA data_version`)
	must(open())
	if after := number(`PRAGMA data_version`); after != before {
		t.Fatal("opening recorded something")
	}

	_, err = db.Exec(`DROP VIEW withdrawn; CREATE VIEW withdrawn AS SELECT 'everything' AS ticket; PRAGMA user_version=1`)
	must(err)
	must(open())
	if number(`SELECT count(*) FROM withdrawn`) != 0 {
		t.Fatal("the old view is still there")
	}

	_, err = db.Exec(`DROP TABLE exhausted; CREATE TABLE exhausted(reason TEXT); INSERT INTO exhausted VALUES('kept'); PRAGMA user_version=1`)
	must(err)
	if err = open(); err == nil || !strings.Contains(err.Error(), "exhausted.supply") {
		t.Fatal("opened a store without a column it needs", err)
	}
	if number(`PRAGMA user_version`) != 1 || number(`SELECT count(*) FROM exhausted WHERE reason='kept'`) != 1 {
		t.Fatal("changed a store it could not open")
	}
}
