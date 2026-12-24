package execution

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gui2/internal/project"
)

// Models, efforts and the reserve are compared by editing this file between
// runs. An edit that does not apply would credit one setting with the results of
// another. Another build may know more roles and fields, and its file is read.
func TestEditedSettingsApply(t *testing.T) {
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
	_, err = p.Operations()
	must(err)
	must(Settings{Home: root}.Record(p))
	name, err := settingsPath(p)
	must(err)
	data, err := os.ReadFile(name)
	must(err)
	set, err := ReadSettings(p)
	must(err)
	designer, planner := set.role("designer", ""), set.role("planner", "")
	edit := func(from, to string) (Settings, error) {
		t.Helper()
		if !strings.Contains(string(data), from) {
			t.Fatal("not recorded: ", from, string(data))
		}
		must(os.WriteFile(name, []byte(strings.Replace(string(data), from, to, 1)), 0600))
		return ReadSettings(p)
	}
	set, err = edit(`"designer": {
      "Model": "`+designer.Model+`"`, `"designer": {
      "Model": "another"`)
	must(err)
	if got := set.role("designer", ""); got.Model != "another" || got.Effort != designer.Effort {
		t.Fatal(got)
	}
	if got := set.role("planner", ""); got != planner {
		t.Fatal("changed another role", got)
	}
	if set, err = edit(`"OrdersAhead": 4`, `"OrdersAhead": 7`); err != nil || set.OrdersAhead != 7 {
		t.Fatal(set.OrdersAhead, err)
	}
	// A file from before the field has the standard; a slip is named, not ignored.
	set, err = edit(`"Cache": "1h"`, `"Cache": ""`)
	must(err)
	if got := [2]string{set.role("architect", "").Cache, set.role("designer", "").Cache}; got != [2]string{"1h", "5m"} {
		t.Fatal(got)
	}
	if set, err = edit(`"Cache": "5m"`, `"Cache": "1h"`); err != nil || set.role("code", "").Cache != "1h" {
		t.Fatal(set.Roles, err)
	}
	if _, err = edit(`"Cache": "5m"`, `"Cache": "2h"`); err == nil || !strings.Contains(err.Error(), `"5m" or "1h"`) {
		t.Fatal(err)
	}
	// Nobody's context is compacted earlier until somebody says so, and not at a number that would do it at every call.
	if got := set.role("planner", "").CompactAt; got != 0 || strings.Contains(string(data), "CompactAt") {
		t.Fatal(got, string(data))
	}
	set, err = edit(`"planner": {`, `"planner": {"CompactAt": 400000,`)
	if got := [2]int{set.role("planner", "").CompactAt, set.role("designer", "").CompactAt}; err != nil || got != [2]int{400000, 0} {
		t.Fatal(got, err)
	}
	if _, err = edit(`"planner": {`, `"planner": {"CompactAt": 16000,`); err == nil || !strings.Contains(err.Error(), "CompactAt of planner is 16000; it has to be at least 100000, because a compaction can leave more than half of that") {
		t.Fatal(err)
	}
	set, err = edit(`"designer": {`, `"tester": {"Model": "x", "Patience": 1},
    "designer": {
      "Patience": 1,`)
	must(err)
	if got := set.role("designer", ""); got != designer {
		t.Fatal(got)
	}
	if _, err = edit(`"Home"`, `"Unknown": {"a": 1}, "Home"`); err != nil {
		t.Fatal(err)
	}
}
