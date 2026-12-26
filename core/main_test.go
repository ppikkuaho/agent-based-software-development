package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A new project costs none of the others anything: their entries stay whole, no
// folder gets the repository of another, and a file that cannot be understood
// stays as it is.
func TestEnterKeepsAllOtherProjects(t *testing.T) {
	home := t.TempDir()
	p := &projects{path: filepath.Join(home, "projects.json")}
	repository := func(name string) string { return filepath.Join(home, "projects", name+".git") }
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(p.path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		text, err := os.ReadFile(p.path)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	filled := ""
	fill := func(repository string) error { filled = repository; return nil }

	old, err := json.Marshal(repository("old"))
	if err != nil {
		t.Fatal(err)
	}
	entry := `{"folder": "/the/old", "orders": 3, "later": {"a & b": [12345678901234567890]}}`
	write(`{` + string(old) + `: ` + entry + `}`)
	if err := p.enter("new", "/the/new", fill); err != nil || filled != repository("new") {
		t.Fatalf("enter gave %v and filled %q", err, filled)
	}
	var got, want map[string]any
	if err := json.Unmarshal([]byte(read()), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{`+string(old)+`: `+entry+`}`), &want); err != nil {
		t.Fatal(err)
	}
	want[repository("new")] = map[string]any{"folder": "/the/new"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the file has %v, not %v", got, want)
	}
	if project := p.project("/the/new/below"); project != repository("new") {
		t.Errorf("the new folder belongs to %q", project)
	}

	// refused does one enter that has to fail and to leave the file alone.
	refused := func(why, name string, fill func(string) error) {
		t.Helper()
		before := read()
		if err := p.enter(name, "/another", fill); err == nil {
			t.Errorf("%s: not refused", why)
		}
		if after := read(); after != before {
			t.Errorf("%s: the file became %s", why, after)
		}
	}
	untouched := func(repository string) error { t.Errorf("%s was filled", repository); return nil }
	refused("the name of another folder", "old", untouched)
	refused("the same name on the disk of a Mac", "OLD", untouched)
	refused("the repository was not filled", "third", func(string) error { return errors.New("no") })
	if err := p.enter("third", "/another", func(string) error { write(`{"half`); return nil }); err == nil || read() != `{"half` {
		t.Errorf("the file broke while the repository was filled: enter gave %v, and the file became %s", err, read())
	}
	refused("a file that is cut off", "third", untouched)
	write(`{"/a.git": "/the/folder"}`)
	refused("an entry that is none", "third", untouched)
}
