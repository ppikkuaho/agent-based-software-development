package integration_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gui2/internal/development"
	"gui2/internal/integration"
)

// A reviewer relies on this instead of searching, so another version's check
// would be false proof. Landings from outside share one stream, by which the
// queue's results are found elsewhere. And since most versions have no check,
// one that is missing must be an answer, not an error that stops the review.
func TestMergeCheckIsOfExactlyThatVersion(t *testing.T) {
	root := t.TempDir()
	q := integration.Queue{State: filepath.Join(root, "queue"), Checks: development.GoCheck{Runs: filepath.Join(root, "runs")}}
	write := func(text string, path ...string) string {
		t.Helper()
		name := filepath.Join(append([]string{root}, path...)...)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	expect := func(version string, want development.MergeCheck) {
		t.Helper()
		if want.Run != "" {
			want.Run = filepath.Join(root, "runs", want.Run)
		}
		got := q.MergeCheck(version)
		if want.Reason != "" && strings.Contains(got.Reason, want.Reason) {
			want.Reason = got.Reason
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, want %+v", version, got, want)
		}
	}
	missing := func(run, reason string) development.MergeCheck {
		return development.MergeCheck{Run: run, Outcome: "missing", Reason: reason}
	}
	expect("one", missing("", "")) // before the queue's first result

	var rows string
	for i, version := range []string{"one", "two", "gone", "cut", "other"} {
		rows += fmt.Sprintf(`{"id":"%d","stream":"outside","candidate":"c%[1]d","outcome":"landed","tested":%[2]q,"merge":%[2]q,"item":"item-%[1]d"}`+"\n", i, version)
		write("run-"+version, "runs", "gates", fmt.Sprint("item-", i))
	}
	rows += `{"id":"9","stream":"outside","candidate":"c9","outcome":"refused","tested":"refused","merge":null,"item":"item-0"}` + "\n"
	results := write(rows, "queue", "results.jsonl")
	write(`{"Run":"run-one","Revision":"one","Operation":"go","Outcome":"pass"}`, "runs", "run-one", "result.json")
	write(`{"Run":"run-two","Revision":"two","Outcome":"pass","Parts":[{"Check":"go","Run":"run-a","Outcome":"pass"},{"Check":"freehand","Run":"run-b","Outcome":"pass"}]}`, "runs", "run-two", "result.json")
	write(`{"Run":"run-other","Revision":"one","Operation":"go","Outcome":"pass"}`, "runs", "run-other", "result.json")
	cut := write(`{"Run":`, "runs", "run-cut", "result.json")

	expect("one", development.MergeCheck{Run: "run-one", Outcome: "pass"})
	expect("two", development.MergeCheck{Run: "run-two", Outcome: "pass", Checks: []development.NamedOutcome{{Name: "go", Outcome: "pass"}, {Name: "freehand", Outcome: "pass"}}})
	expect("gone", missing("run-gone", "its folder is gone"))
	expect("cut", missing("run-cut", "its result cannot be read"))
	expect("other", missing("", "different candidate"))
	for _, never := range []string{"never", "refused", "c0", ""} {
		expect(never, missing("", ""))
	}
	// Without its result, what was asked still tells another commit.
	write(`{"Run":"run-cut","Revision":"one","Operation":"go"}`, "runs", "run-cut", "gate")
	if err := os.Remove(cut); err != nil {
		t.Fatal(err)
	}
	expect("cut", missing("", "different candidate"))
	if err := os.Remove(filepath.Join(root, "runs", "gates", "item-0")); err != nil {
		t.Fatal(err)
	}
	expect("one", missing("", "no such file"))
	write("not JSON", "queue", filepath.Base(results))
	expect("one", missing("", "invalid character"))
}
