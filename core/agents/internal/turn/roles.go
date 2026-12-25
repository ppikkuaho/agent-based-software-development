package turn

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

// Role is what the program knows of a role beside its text.
type Role struct {
	One                  bool // there is one agent of it in a project, not a new one for each order
	Window               bool // the person can talk with it
	Model, Effort, Cache string
	Limit                int // from so many tokens on a conversation is shortened; 0: when the model's window is nearly full
}

const opus = "claude-opus-5-6"

// roles has every role that the texts name; other is for one that a project has
// added by writing its text.
var (
	roles = map[string]Role{
		"manager":        {true, true, opus, "high", "1h", 400_000},
		"planner":        {true, false, opus, "high", "1h", 400_000},
		"test-engineer":  {true, false, opus, "high", "1h", 400_000},
		"architect":      {true, false, opus, "xhigh", "1h", 400_000},
		"coordinator":    {true, false, opus, "medium", "1h", 400_000},
		"design-planner": {false, false, opus, "high", "1h", 0},
		"builder":        {false, false, opus, "medium", "1h", 0},
		"designer":       {false, false, opus, "high", "5m", 0},
		"reviewer":       {false, false, opus, "high", "5m", 0},
		"tester":         {false, false, opus, "high", "5m", 0},
	}
	other = Role{false, false, opus, "high", "1h", 0}
)

// One says whether there is one agent of that role in a project.
func One(role string) bool { return roles[role].One }

// Role gives what holds for a turn that begins now: the table, with what
// roles.json changes of it. The file is written by hand and names only that:
// {"designer": {"model": "...", "effort": "high", "cache": "1h", "limit": 400000}}.
func (t Turns) Role(name string) Role {
	r, ok := roles[name]
	if !ok {
		r = other
	}
	set := changes(filepath.Join(t.home, "roles.json"))[name]
	r.Model = cmp.Or(set.Model, r.Model)
	r.Effort = cmp.Or(set.Effort, r.Effort)
	r.Cache = cmp.Or(set.Cache, r.Cache)
	r.Limit = cmp.Or(set.Limit, r.Limit)
	return r
}

// changes gives what the file says. One that cannot be understood counts as if
// it were not there.
func changes(file string) map[string]Role {
	text, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var all map[string]Role
	if err == nil {
		err = json.Unmarshal(text, &all)
	}
	if err != nil {
		log.Printf("%s counts as if it were not there: %v", file, err)
		return nil
	}
	return all
}
