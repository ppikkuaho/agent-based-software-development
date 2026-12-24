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
// a running project, and the older one goes on using it. A view of the other
// build gives wrong answers without an error, and a missing column fails in the
// middle of the work.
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

	_, err = db.Exec(`CREATE VIEW withdrawn AS SELECT 'everything' AS ticket;
 DROP TABLE taken; DROP INDEX pending_messages;
 DROP TABLE project_control; CREATE TABLE project_control(singleton INTEGER PRIMARY KEY); INSERT INTO project_control VALUES(1)`)
	must(err)
	s, err := Open(p)
	must(err)
	defer s.Close()
	var n int
	must(s.db.QueryRow(`SELECT count(*) FROM withdrawn`).Scan(&n))
	if n != 0 {
		t.Fatal("answered from the other build's view")
	}
	if number(`SELECT count(*) FROM withdrawn`) != 1 {
		t.Fatal("changed the other build's view")
	}
	if number(`SELECT count(*) FROM project_control WHERE singleton=1 AND paused=0`) != 1 {
		t.Fatal("no new column, or its row is lost")
	}
	if number(`SELECT count(*) FROM sqlite_master WHERE name IN ('taken','pending_messages')`) != 2 {
		t.Fatal("a table or an index is still missing")
	}
	before = number(`PRAGMA data_version`)
	must(open())
	if number(`PRAGMA data_version`) != before {
		t.Fatal("opening recorded something again")
	}

	// Earlier builds allowed only one design at a time.
	_, err = db.Exec(`CREATE UNIQUE INDEX one_active_designer ON design_starts((1)) WHERE finished IS NULL`)
	must(err)
	must(open())
	if number(`SELECT count(*) FROM sqlite_master WHERE name='one_active_designer'`) != 0 {
		t.Fatal("still only one design at a time")
	}
	before = number(`PRAGMA data_version`)
	must(open())
	if number(`PRAGMA data_version`) != before {
		t.Fatal("opening recorded something after the index was gone")
	}

	// The other build could not write rows without this column. The table is
	// empty, so SQLite would add it.
	_, err = db.Exec(`DROP TABLE exhausted; CREATE TABLE exhausted(reason TEXT)`)
	must(err)
	if err = open(); err == nil || !strings.Contains(err.Error(), "exhausted.supply") {
		t.Fatal("added a column that the other build does not fill", err)
	}
	if number(`SELECT count(*) FROM pragma_table_info('exhausted')`) != 1 {
		t.Fatal("changed a store it could not open")
	}
}
