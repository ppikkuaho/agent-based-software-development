// Package commands is the Interface: the person and the agents talk to it. It
// takes a command, knows who is calling and for which project, and calls one of
// the doors.
package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"core/commands/internal/way"
	"core/commands/internal/words"
)

// Parts are the doors that a command can call. Of Store only the act is used.
type Parts = words.Parts

// Serve is `core serve`: it answers the calls that come through socket, until
// ctx is done. Then it takes no new call, answers those in hand, and returns nil.
// Who calls later waits for the next program.
func Serve(ctx context.Context, socket string, p Parts) error {
	return way.Serve(ctx, socket, func(r way.Request) way.Answer { return words.Do(p, r) })
}

// Call is every other `core ...`: it hands words and in to the program behind
// socket, writes the answer to out and gives the exit code. While that program is
// being exchanged or started again, it waits. If out does not take the whole
// answer, Call reports this on stderr and returns 1 without repeating the command.
func Call(socket string, words []string, in io.Reader, out io.Writer) (exit int) {
	r, err := request(words, in)
	if err != nil {
		fmt.Fprintf(out, "Nothing was done: %v\n", err)
		return 1
	}
	return way.Call(socket, r, out)
}

// request adds to the words what only the caller's side knows: who calls, for
// which project, from which folder, and the text, if one belongs to them.
func request(said []string, in io.Reader) (r way.Request, err error) {
	r = way.Request{Agent: os.Getenv("CORE_AGENT"), Project: os.Getenv("CORE_PROJECT"), Words: said}
	if r.Dir, err = os.Getwd(); err != nil {
		return r, err
	}
	if r.Project != "" {
		// The project is known by its path, so every way to write it has to be the same.
		if r.Project, err = filepath.Abs(r.Project); err != nil {
			return r, err
		}
	}
	if !words.TakesText(said) {
		return r, nil // in may never end
	}
	if f, ok := in.(*os.File); ok {
		if about, err := f.Stat(); err == nil && about.Mode()&os.ModeCharDevice != 0 {
			return r, nil // a terminal: there is no text, and nobody should have to end one
		}
	}
	defer time.AfterFunc(5*time.Second, func() {
		fmt.Fprintln(os.Stderr, "core waits for the end of the text on stdin. If you have none, call it with </dev/null")
	}).Stop()
	r.In, err = io.ReadAll(in)
	return r, err
}
