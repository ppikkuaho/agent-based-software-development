package commands_test

import (
	"os"
	"path/filepath"
	"testing"

	"core/commands"
	"core/documents"
)

// The charter does not change unnoticed when it is read, changed and written back
// by command: it stays the same to the last letter. And an edit in the file that a
// refused write has found is recorded, so the version the writer is told exists.
func TestTextStaysTheSameToTheLastLetter(t *testing.T) {
	p := newProgram(t, func(home string) commands.Parts {
		return commands.Parts{Agents: noAgents{}, Documents: documents.New(func(string) (string, error) { return home, nil })}
	})
	t.Setenv("CORE_AGENT", "manager-1")
	t.Setenv("CORE_PROJECT", "/some/project.git")
	p.start(t)
	expect := func(want answer, text string, words ...string) {
		t.Helper()
		if got := receive(t, p.call(text, words...)); got != want {
			t.Errorf("%q gave %+v, not %+v", words, got, want)
		}
	}

	const text = "# Charter\n\n\"Yes\", she said, 'no' <&>, and \\n is no new line.\n\tÄpfel, Öl, süß\n\nno new line at the end"
	expect(answer{"", 1}, "", "read", "charter", "version", "0") // it would show the newest
	draft := receive(t, p.call("", "read", "charter")).text
	expect(answer{draft, 1}, "unseen", "write", "charter")
	expect(answer{"", 1}, text, "write", "chatrer", "version", "0")
	expect(answer{"charter, version 1\n", 0}, text, "write", "charter", "version", "0")
	expect(answer{text, 1}, "unseen", "write", "charter", "version", "0")
	expect(answer{"", 1}, "", "read", "charter", "version", "0")
	expect(answer{text, 0}, "", "read", "charter")
	expect(answer{"", 1}, text, "write", "charter", "1") // why goes to stderr
	expect(answer{"charter, version 2\n", 0}, text+"\n\n", "write", "charter", "version", "1")
	expect(answer{text + "\n\n", 0}, "", "read", "charter")

	const edited = "edited in the file"
	if err := os.WriteFile(filepath.Join(p.home, ".gui2/charter.md"), []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	expect(answer{edited, 1}, "unseen", "write", "charter", "version", "2")
	// Read by its number, a version comes from the records only.
	expect(answer{edited, 0}, "", "read", "charter", "version", "3")
}
