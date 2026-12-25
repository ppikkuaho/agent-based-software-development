// Package commands is the Interface: the person and the agents talk to it. It
// takes a command, knows who is calling and for which project, and calls one of
// the doors.
package commands

import (
	"io"

	"core/agents"
	"core/documents"
	"core/housekeeping"
	"core/machines"
	"core/mergequeue"
	"core/storage"
	"core/tracker"
)

// Parts are the doors that a command can call. Of Store only the act is used.
type Parts struct {
	Store        *storage.Store
	Machines     machines.Door
	Documents    documents.Door
	Agents       agents.Door
	Queue        mergequeue.Door
	Tracker      tracker.Door
	Housekeeping housekeeping.Door
}

// Serve is `core serve`: it answers the calls that come through socket, until it
// is ended.
func Serve(socket string, p Parts) error { panic("not built yet: commands.Serve") }

// Call is every other `core ...`: it hands words and in to the program behind
// socket, writes the answer to out and gives the exit code. While that program is
// being exchanged or started again, it waits.
func Call(socket string, words []string, in io.Reader, out io.Writer) (exit int) {
	panic("not built yet: commands.Call")
}
