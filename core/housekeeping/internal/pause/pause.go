// Package pause has the records that say what is paused: all projects, or one by itself.
//
// An older version reads only the record of all. While just single projects are paused,
// that one says On too, so that none of them goes on by a way back.
package pause

import (
	"time"

	"core/storage"
)

// Pause is one that is on.
type Pause struct {
	Project string // "": all
	By      string // who set it last; "": an older version, which does not record it
	Why     string // begins with By, because older versions show only this
	Since   time.Time
	ByUser  bool // Look finds it out; in a record it is always false
}

type record struct {
	On bool
	Pause
	ForOlder bool // only single projects are paused; an older version that sets a pause drops this
}

const only = "only" // the key of the record of all

var (
	ofAll = storage.Of[record]("housekeeping", "pause")
	ofOne = storage.Of[record]("housekeeping", "pause of one") // by project
)

// ofUser has each pause that the user has set or ended, with their words that ended it. The
// key has its beginning: one that an older version has begun since is not in here.
var ofUser = storage.Of[string]("housekeeping", "pause of the user")

func (p Pause) key() string { return p.Since.UTC().Format(time.RFC3339Nano) + " " + p.Project }

// Look gives every pause that is on, that of all first.
func Look(a *storage.Act) (on []Pause) {
	for _, r := range append(ofAll.All(a), ofOne.All(a)...) {
		if r.On && !r.ForOlder {
			_, r.ByUser = ofUser.Get(a, r.key())
			on = append(on, r.Pause)
		}
	}
	return on
}

// Of gives the pause of project alone, or that of all if it is "". False: it is not on.
func Of(a *storage.Act, project string) (Pause, bool) {
	for _, p := range Look(a) {
		if p.Project == project {
			return p, true
		}
	}
	return Pause{}, false
}

func Begin(a *storage.Act, project, by string, byUser bool, why string) {
	r := record{On: true, Pause: Pause{Project: project, By: by, Why: by + ": " + why, Since: time.Now()}}
	if before, on := Of(a, project); on {
		r.Since = before.Since
	}
	put(a, r)
	if byUser {
		ofUser.Put(a, r.key(), "")
	}
}

// End ends the pause of project, and keeps said, the words of the user that end it.
func End(a *storage.Act, project, said string) {
	if p, on := Of(a, project); on && said != "" {
		ofUser.Put(a, p.key(), said)
	}
	put(a, record{Pause: Pause{Project: project}})
}

// Start ends the pauses of single projects if an older version has resumed: it empties
// the record of all, and does not know the others.
func Start(a *storage.Act) {
	if r, _ := ofAll.Get(a, only); !r.On {
		for _, p := range Look(a) {
			End(a, p.Project, "")
		}
	}
}

// put records r, and in the same act what an older version has to read.
func put(a *storage.Act, r record) {
	if r.Project == "" {
		ofAll.Put(a, only, r)
	} else {
		ofOne.Put(a, r.Project, r)
	}
	if on := Look(a); len(on) == 0 {
		ofAll.Put(a, only, record{})
	} else if on[0].Project != "" {
		ofAll.Put(a, only, forOlder(on))
	}
}

// forOlder says what matters in its first line, because core list shows no more.
func forOlder(on []Pause) record {
	var projects, reasons string
	for _, p := range on {
		projects += " " + p.Project
		reasons += "\n" + p.Project + ": " + p.Why
	}
	return record{On: true, ForOlder: true, Pause: Pause{Since: on[0].Since, Why: "Only for" + projects +
		", but this version can pause only all. Ask the user before core resume: here it wakes all." + reasons}}
}
