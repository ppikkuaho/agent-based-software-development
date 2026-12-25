// Package copies knows when a copy is due, the way to the other machine and how
// many copies stay.
package copies

import (
	"time"

	"core/storage"
)

type Copies struct{ store *storage.Store }

func New(s *storage.Store) *Copies { return &Copies{s} }

// Step makes the copy if one is due. When it is called, and what it returns, is
// said at the loop of Housekeeping. Not built yet: it does nothing.
func (c *Copies) Step() (again time.Time) { return time.Time{} }
