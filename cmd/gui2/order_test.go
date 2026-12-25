package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gui2/internal/project"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// said gives the text to the command on stdin and returns what it prints.
func said(t *testing.T, text string, command func() error) (string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "in"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(filepath.Join(dir, "in"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdin, stdout := os.Stdin, os.Stdout
	defer func() { os.Stdin, os.Stdout = stdin, stdout }()
	os.Stdin, os.Stdout = in, out
	failed := command()
	if _, err = out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	answer, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(answer), failed
}

// What an agent writes as plain text reaches the implementer unchanged, and of
// a new version only what it names changes. A mistake here is recorded as a
// valid order, so nothing later would notice it.
func TestAnOrderIsWrittenAsText(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	t.Setenv("HOME", root)
	t.Setenv("FREEHAND_HOME", root)
	p, err := project.Establish(project.Session{Home: root, ID: "manager"}, "", filepath.Join(root, "project"))
	must(err)
	s, err := work.Open(p)
	must(err)
	defer s.Close()
	worktest.Production(t, p, s, 1)
	dir, err := p.Operations()
	must(err)
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"Models":[{"Model":"small"}]}`), 0600))
	path, lock, err := session(root, "planner", root, map[string]any{})
	must(err)
	defer lock.Close()
	t.Setenv("FREEHAND_SESSION", path)
	detail := func(text string) work.DetailReceipt {
		t.Helper()
		answer, err := said(t, text, func() error { return plan([]string{"detail", p.Workspace}) })
		must(err)
		var r work.DetailReceipt
		must(json.Unmarshal([]byte(answer), &r))
		return r
	}
	order := func(revision string) (o work.Order) {
		t.Helper()
		text, err := p.Revision(revision)
		must(err)
		must(json.Unmarshal([]byte(text), &o))
		return o
	}

	goal := "    indented \"quotes\", a \\ and \\n, <b> & ü\n\n### A heading\n```go\nfmt.Println(\"## no field\")\n ## nor this\n```"
	text := "\n## Ticket\nD\n## Title\nRepair\n## Reason\nr\n## Acceptance\na\n## Goal\n\n \n" + goal + "\n\n\n## Boundaries\nb\n## Sources\ns\n## Verification\nv\n" +
		"## Files\ndocs/one.md\n\n docs/two.md\n## Model\nsmall\n## Sensitive\ntrue\n## ExpectedLines\n120\n"
	yes, lines := true, uint(120)
	whole := work.TicketDetail{Ticket: "D", Title: "Repair", Reason: "r", Acceptance: "a", Goal: goal, Boundaries: "b", Sources: "s", Verification: "v",
		Files: []string{"docs/one.md", "docs/two.md"}, Model: "small", Sensitive: &yes, ExpectedLines: &lines}
	data, err := json.Marshal(whole)
	must(err)
	first := detail(text)
	if again := detail(text); again != first {
		t.Fatal("a repeat got", again, "not", first)
	}
	if same := detail(string(data)); same != first {
		t.Fatal("the same order as JSON got", same, "not", first)
	}
	if o := order(first.Revision); o.Goal != goal {
		t.Fatalf("got %q\nwant %q", o.Goal, goal)
	}

	kept := func(o work.Order) bool {
		return o.Goal == goal && slices.Equal(o.Files, whole.Files) && o.Model == "small" && o.Sensitive != nil && *o.Sensitive && *o.ExpectedLines == 120
	}
	change := "## Previous\n" + first.Revision + "\n## Boundaries\nonly here\n"
	second := detail(change)
	if o := order(second.Revision); o.Ticket != "D" || o.Boundaries != "only here" || !kept(o) {
		t.Fatalf("more changed than the boundaries: %+v", o)
	}
	if again := detail(change); again != second {
		t.Fatal("a repeated change got", again, "not", second)
	}
	third := detail(`{"Previous":"` + second.Revision + `","Boundaries":"as JSON"}`)
	if o := order(third.Revision); o.Boundaries != "as JSON" || !kept(o) {
		t.Fatalf("more changed with JSON: %+v", o)
	}
	fourth := detail("## Previous\n" + third.Revision + "\n## Files\n## Model\n\n## Sensitive\n## ExpectedLines\n")
	if o := order(fourth.Revision); o.Files != nil || o.Model != "" || o.Sensitive != nil || o.ExpectedLines != nil || o.Goal != goal || o.Boundaries != "as JSON" {
		t.Fatalf("given empty: %+v", o)
	}

	for text, words := range map[string]string{
		"## Goals\nx":            `no field "Goals", only Ticket, Goal, Boundaries,`,
		"## goal\nx":             `no field "goal"`,
		"Do this\n## Goal\nx":    `"Do this" stands before the first field`,
		"## Goal\nx\n## Goal\ny": "Goal is given twice",
		"## Sensitive\nyes":      "Sensitive takes JSON",
		`{"Goals":"x"}`:          `unknown field "Goals"`,
		"":                       "EOF",
	} {
		if _, err := said(t, text, func() error { return plan([]string{"detail", p.Workspace}) }); err == nil || !strings.Contains(err.Error(), words) {
			t.Fatalf("%q was answered with %v", text, err)
		}
	}
	// Only a whole JSON list of texts is one; all else is a text on each line.
	for value, want := range map[string][]string{
		`["docs/one.md", "a \"b\""]`: {"docs/one.md", `a "b"`},
		"[\n \"a\",\n \"b\"\n]\n":    {"a", "b"},
		"[]":                         {},
		"[a].md\n b":                 {"[a].md", "b"},
		`["a", 1]`:                   {`["a", 1]`},
		`["a", null]`:                {`["a", null]`},
		"[\"a\"]\nb":                 {`["a"]`, "b"},
		"null":                       {"null"},
	} {
		var d work.TicketDetail
		if _, err := said(t, "## Files\n"+value, func() error { return input(&d) }); err != nil || !slices.Equal(d.Files, want) {
			t.Fatalf("%q was read as %q, %v", value, d.Files, err)
		}
	}
	// Fields of a part of the object, and a list of objects.
	var draft work.ImplementationPlan
	_, err = said(t, "## Job\nj\n## Tickets\n[{\"Ticket\":\"T\"}]\n", func() error { return input(&draft) })
	if err != nil || draft.Job != "j" || len(draft.Tickets) != 1 || draft.Tickets[0].Ticket != "T" {
		t.Fatal(draft, err)
	}
	// What takes no object is not read as text.
	var ids []int64
	if _, err = said(t, "[1,2]", func() error { return input(&ids) }); err != nil || len(ids) != 2 {
		t.Fatal(ids, err)
	}
}
