// Package versions knows the folders of the versions, and how one is tried and
// turned back.
package versions

import (
	"time"

	"core/storage"
)

type Versions struct {
	store *storage.Store
	end   func()
}

func New(s *storage.Store, end func()) *Versions { return &Versions{s, end} }

// Use records that the version in folder is to come into use. A Step follows once
// the act is recorded.
func (v *Versions) Use(a *storage.Act, folder string) error {
	panic("not built yet: housekeeping.Use")
}

// Step goes on with the version that is coming into use. When it is called, and
// what it returns, is said at the loop of Housekeeping. Not built yet: it does
// nothing.
func (v *Versions) Step() (again time.Time) { return time.Time{} }
