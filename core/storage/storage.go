// Package storage sees to it that nothing gets lost. Every part keeps its
// records and its files here, and no part sees another's.
//
// A database that cannot be read or written ends the program, so reading and
// recording return no errors.
package storage

import "core/number"

// Store is the records and files of the whole program.
type Store struct{}

// Act is recorded whole or not at all, and there is one at a time. Every
// operation of a part belongs to one. Nothing slow happens inside it: Git, other
// machines and programs come in After.
type Act struct{}

// Records is one drawer of one part, with values of one type.
type Records[T any] struct{}

// Open opens the records in folder. It waits until the program that had them
// before has ended, so two programs never share them.
func Open(folder string) (*Store, error) { panic("not built yet: storage.Open") }

// Act runs do as one act. If do returns an error, nothing is recorded, no After
// runs, and the caller gets the error. Inside an act nobody begins another one:
// it would wait for itself for ever.
func (s *Store) Act(do func(a *Act) error) error { panic("not built yet: storage.Act") }

// Folder is the part's own place for files. No other part uses it.
func (s *Store) Folder(part string) string { panic("not built yet: storage.Folder") }

// Copy writes a copy of the records to a new place, while work goes on.
func (s *Store) Copy(to string) error { panic("not built yet: storage.Copy") }

// Close is the end of the program. The next one may open the records.
func (s *Store) Close() { panic("not built yet: storage.Close") }

// Number gives the next number. None is given twice, also after a restart.
func (a *Act) Number() number.N { panic("not built yet: storage.Number") }

// After has do run once the act is recorded, and not at all if it is not. do
// may be slow, and may begin an act of its own. The order of several is not
// promised.
func (a *Act) After(do func()) { panic("not built yet: storage.After") }

// Of is the drawer of a part for one kind of record. A value is kept as JSON, so
// a new field needs no conversion: it is empty in an old record.
func Of[T any](part, kind string) Records[T] { panic("not built yet: storage.Of") }

// Get is the value recorded under key, and whether there is one.
func (r Records[T]) Get(a *Act, key any) (T, bool) { panic("not built yet: storage.Get") }

// Put records value under key, in place of the one that was there.
func (r Records[T]) Put(a *Act, key any, value T) { panic("not built yet: storage.Put") }

// All is every value of the drawer, the oldest first. Changing a value does not
// change its place.
func (r Records[T]) All(a *Act) []T { panic("not built yet: storage.All") }
