package sessions

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Protects the waking of a session whose process ended during a command. In a
// real run such a session could never be woken again. Now it is woken and has to
// be told of the command, once: the conversation does not have it.
func TestCommandCutOffIsKnownUntilTheNextTurn(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "log", "outputs"), 0700))
	file := filepath.Join(dir, "log", "outputs", "t002_c1.txt")
	must(os.WriteFile(file, []byte("$ sleep 100\n"), 0600))
	const done = `{"kind":"model_call"}
{"kind":"tool_call","tool":"bash","turn":1}
{"kind":"tool_result","tool":"bash","output":"/x/t001_c1.txt"}
`
	const cut = done + `{"kind":"model_call"}
{"kind":"tool_call","tool":"bash","turn":2}
`
	for name, c := range map[string]struct {
		journal string
		want    []string
	}{
		"every command answered":       {done, nil},
		"ended during a command":       {cut, []string{file}},
		"the next turn has begun":      {cut + `{"kind":"user"}`, nil},
		"the request was never run":    {done + `{"kind":"model_call"}{"kind":"tool_call","tool":"bash","turn":3}`, nil},
		"cut off again in a next turn": {cut + `{"kind":"user"}{"kind":"model_call"}{"kind":"tool_call","tool":"bash","turn":2}`, []string{file}},
	} {
		must(os.WriteFile(filepath.Join(dir, "log", "journal.jsonl"), []byte(c.journal), 0600))
		a, err := Activity{Status: "running"}.withJournal(dir, nil)
		if err != nil || !slices.Equal(a.CutOff, c.want) {
			t.Error(name, a.CutOff, err)
		}
	}
}
