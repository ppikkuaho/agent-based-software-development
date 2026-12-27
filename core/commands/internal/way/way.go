// Package way brings a command to the running program and its answer back. Nobody
// else knows of the socket, of waiting while the program is exchanged, or of
// answers that get lost.
package way

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Request is one command: who calls, for which project, from which folder, the
// words, and the text that came on stdin.
type Request struct {
	Agent, Project, Dir string
	Words               []string
	In                  []byte // bytes, because JSON would change a string that is not UTF-8
}

// Answer is what the caller reads, and the exit. With Ask it is not over yet: the
// caller prints Text, waits a second and asks again with these words. With Become
// the caller prints Text and then turns into the program of this command line,
// which gets its terminal and gives the exit.
type Answer struct {
	Text   string
	Note   string // for stderr: about Text, but no part of it
	Exit   int
	Ask    []string
	Become []string
}

const lost = "The answer was lost because core ended. The command may have been carried out. core list shows what is open.\n"

// Serve gives do every request that comes through socket, until ctx is done.
// Then it removes the socket, waits until the requests in hand are answered, and
// returns nil. A request is in hand once all of it has been read; one that comes
// later is not carried out. Several can come at once. The caller has made sure
// that no other program uses the socket.
func Serve(ctx context.Context, socket string, do func(Request) Answer) error {
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	door, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer door.Close()
	defer context.AfterFunc(ctx, func() { door.Close() })()
	var inHand sync.RWMutex // read-locked by each request in hand, locked for good at the end
	for {
		caller, err := door.Accept()
		if ctx.Err() != nil {
			inHand.Lock()
			return nil
		}
		if err != nil {
			return err
		}
		go func() {
			defer caller.Close()
			var r Request
			if json.NewDecoder(caller).Decode(&r) != nil {
				return // the caller ended before it had said everything
			}
			if !inHand.TryRLock() {
				return // the program is ending
			}
			defer inHand.RUnlock()
			// If the caller has ended meanwhile, nobody is there to read the answer.
			json.NewEncoder(caller).Encode(do(r))
		}()
	}
}

// Call sends r, writes what is answered to out and gives the exit, unless the
// answer has it become another program. A first request is sent once only, because
// carried out twice it could start two builders on one order. A question from Ask
// is asked until it is answered.
func Call(socket string, r Request, out io.Writer) (exit int) {
	for first := true; ; first = false {
		answer, err := ask(socket, r)
		if err != nil && first {
			io.WriteString(out, lost)
			return 1
		}
		if err == nil {
			io.WriteString(os.Stderr, answer.Note)
			n, err := io.WriteString(out, answer.Text)
			if err == nil && n < len(answer.Text) {
				err = io.ErrShortWrite
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "Could not write the answer: %v. The operation may already have completed.\n", err)
				return 1
			}
			if answer.Become != nil {
				fmt.Fprintf(os.Stderr, "%s could not be started: %v\n", answer.Become[0], become(answer.Become))
				return 1
			}
			if answer.Ask == nil {
				return answer.Exit
			}
			r.Words, r.In = answer.Ask, nil
		}
		time.Sleep(time.Second)
	}
}

// become returns only if the program could not be started.
func become(words []string) error {
	program, err := exec.LookPath(words[0])
	if err != nil {
		return err
	}
	return syscall.Exec(program, words, os.Environ())
}

// ask waits until the program answers the door. An error means that r may have
// reached it and no answer came back.
func ask(socket string, r Request) (answer Answer, err error) {
	program := knock(socket)
	defer program.Close()
	if err := json.NewEncoder(program).Encode(r); err != nil {
		return answer, err
	}
	err = json.NewDecoder(program).Decode(&answer)
	return answer, err
}

func knock(socket string) net.Conn {
	for said := false; ; time.Sleep(200 * time.Millisecond) {
		program, err := net.Dial("unix", socket)
		if err == nil {
			return program
		}
		if !said {
			fmt.Fprintf(os.Stderr, "core does not answer yet, waiting for it: %v\n", err)
			said = true
		}
	}
}
