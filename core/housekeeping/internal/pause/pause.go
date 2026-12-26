// Package pause has the one record that says whether there is a pause.
package pause

import (
	"time"

	"core/storage"
)

type record struct {
	On    bool
	Why   string // what the latest Pause was given
	Since time.Time
}

const only = "only" // the key of the record

var pauses = storage.Of[record]("housekeeping", "pause")

// Look says if there is a pause, why and since when.
func Look(a *storage.Act) (on bool, why string, since time.Time) {
	r, _ := pauses.Get(a, only)
	return r.On, r.Why, r.Since
}

func Pause(a *storage.Act, why string) {
	r, _ := pauses.Get(a, only)
	if !r.On {
		r.Since = time.Now()
	}
	r.On, r.Why = true, why
	pauses.Put(a, only, r)
}

func Resume(a *storage.Act) { pauses.Put(a, only, record{}) }
