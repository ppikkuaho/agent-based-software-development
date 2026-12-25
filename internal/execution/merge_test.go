package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: what dev submit and gui2 submit print, word for word. The beginning
// of the try is for the records, and each implementer would pay to read it.
func TestSubmitDoesNotPrintTheBeginning(t *testing.T) {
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
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	dir, err := p.Operations()
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{}`), 0600))
	m, err := s.Submit(work.Merge{Who: work.Outside, Revision: "commit"})
	must(err)
	must(s.RecordMerge(*m, work.MergeAnswer{Outcome: work.Merged, Commit: "commit", Main: "main", Seconds: map[string]float64{"go": 1}, Began: time.Now()}, "base", "evidence"))
	var out strings.Builder
	must(Submit(p, s, *m, nil, &out))
	if want := `{"Outcome":"merged","Commit":"commit","Main":"main","Seconds":{"go":1}}` + "\n"; out.String() != want {
		t.Errorf("%s, not %s", &out, want)
	}
}
