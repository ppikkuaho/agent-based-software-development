package sessions

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gui2/internal/project"
)

// The tokens of a summary come from here alone. A call that is left out or
// counted twice, or a missing figure read as 0, looks like any other number.
func TestUsageCountsEachCallOnceAndNamesWhatIsMissing(t *testing.T) {
	ref := project.Session{Home: t.TempDir(), ID: "one"}
	dir := filepath.Join(ref.Home, "sessions", ref.ID)
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte(text), 0600)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(want Usage) {
		t.Helper()
		if u, err := ReadUsage(ref); err != nil || u != want {
			t.Fatalf("got %+v %v, want %+v", u, err, want)
		}
	}
	if _, err := ReadUsage(ref); err == nil || errors.Is(err, ErrNoAnswer) {
		t.Fatal("no conversation:", err)
	}
	write("session.json", "{}")
	if _, err := ReadUsage(ref); !errors.Is(err, ErrNoAnswer) {
		t.Fatal(err)
	}
	write(".state/meta.json", `{"status":"idle"}`)
	if _, err := ReadUsage(ref); err == nil || errors.Is(err, ErrNoAnswer) {
		t.Fatal("no journal after a turn:", err)
	}
	const calls = `{"kind":"model_call","input_tokens":100,"cached_tokens":40,"output_tokens":5}
{"kind":"model_call","purpose":"compaction","input_tokens":200,"cached_tokens":0,"output_tokens":7}
{"kind":"finish"}
{"kind":"user"}
{"kind":"model_call","input_tokens":30,"cached_tokens":20,"output_tokens":1}
{"kind":"cache_keepalive","ok":true,"input_tokens":1000,"cached_tokens":900,"output_tokens":0}
{"kind":"cache_keepalive","ok":false,"status":500}
`
	want := Usage{Calls: 3, Input: 1330, Cached: 960, Output: 13}
	write("log/journal.jsonl", calls)
	read(want)
	write("log/journal.jsonl", calls+`{"kind":"model_call","input_to`) // being written
	read(want)
	want.Calls, want.Unmeasured, want.Unreadable = 4, 1, 1
	write("log/journal.jsonl", calls+`{"kind":"model_call","input_tokens":0,"cached_tokens":0,"output_tokens":0}`+"\n"+`{"kind":"mod{"kind":"user"}`+"\n")
	read(want)
}
