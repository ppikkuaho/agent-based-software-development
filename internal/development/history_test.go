package development

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Each part has a result of its own, and the queue's runs lie among those of
// implementers. Counted by folder, one check would be three, and nobody would
// see it in a total. Other tests ask for one run by its name.
func TestHistoryHasEachRequestOnce(t *testing.T) {
	f := newFixture(t)
	check(os.WriteFile(filepath.Join(f.w.Root, "two.sh"), []byte("exit 1"), 0600))
	f.names(twoChecks)
	set, err := f.Check(f.w, What{})
	check(err)
	typed, err := f.Check(f.w, What{Command: &Command{Run: []string{"true"}}})
	check(err)
	gate, err := f.Gate(context.Background(), f.w, "", new(bytes.Buffer))
	check(err)
	f.names(`{}`)
	wrong, err := f.Check(f.w, What{})
	check(err)
	// The form of the build before checks had names.
	for run, key := range map[string]string{"run-old": "check-1", "run-old-gate": "check.sh"} {
		check(os.MkdirAll(filepath.Join(f.Runs, run), 0700))
		text := fmt.Sprintf(`{"Run":%q,"Operation":"Linux Go build, vet and test ./...","Outcome":"pass"}`, run)
		check(os.WriteFile(filepath.Join(f.Runs, run, key), []byte(text), 0600))
		check(os.WriteFile(filepath.Join(f.Runs, run, "result.json"), []byte(text), 0600))
	}
	check(os.MkdirAll(filepath.Join(f.Runs, "gates"), 0700))
	check(os.WriteFile(filepath.Join(f.Runs, "gates", "item-1"), []byte("run-old-gate"), 0600))
	check(os.WriteFile(filepath.Join(f.Runs, "gates", "item-2"), []byte("run-gone"), 0600))
	expect := func(want ...string) {
		t.Helper()
		all, err := f.History()
		check(err)
		var got []string
		for _, r := range all {
			line := fmt.Sprintf("%s queue=%v typed=%v %q missing=%v", r.Run, r.Queue, r.Typed, r.Outcome, r.Missing != "")
			for _, c := range r.Checks {
				line += fmt.Sprintf(" %s:%s", c.Name, c.Outcome)
			}
			got = append(got, line)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("got\n%q\nwant\n%q", got, want)
		}
	}
	others := []string{
		typed.Run + ` queue=false typed=true "pass" missing=false :pass`,
		wrong.Run + ` queue=false typed=false "fail" missing=false checks.json:fail`,
		`run-old queue=false typed=false "pass" missing=false go:pass`,
		`run-old-gate queue=true typed=false "pass" missing=false go:pass`,
		`run-gone queue=true typed=false "" missing=true`,
	}
	expect(append(others,
		set.Run+` queue=false typed=false "fail" missing=false one:pass two:fail`,
		gate.Run+` queue=true typed=false "fail" missing=false one:`+gate.Parts[0].Outcome+` two:fail`)...)
	// Cut off: the parts are still found through their set.
	for _, run := range []string{set.Run, set.Parts[1].Run, gate.Run} {
		check(os.Remove(filepath.Join(f.Runs, run, "result.json")))
	}
	expect(append(others,
		set.Run+` queue=false typed=false "" missing=true one:pass two:`,
		gate.Run+` queue=true typed=false "" missing=true one:`+gate.Parts[0].Outcome+` two:fail`)...)
}
