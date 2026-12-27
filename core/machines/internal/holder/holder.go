// Package holder has the program that keeps a place on a machine and runs what
// it is given there, and the way to talk to it. Nobody else knows how a run is
// ended whole or measured.
package holder

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"core/number"
)

// Program is the holder itself, for Python 3.9 or newer. Its first lines say how
// it is started.
//
//go:embed holder.py
var Program []byte

// Job is what to run: in Folder, or in a copy of Commit.
type Job struct {
	N                  number.N
	Folder             string // of a turn. What it leaves running in other process groups goes on
	Project            string // of a copy. Those of one project share a HOME
	Repository, Commit string // of a copy, with the repository's path on that machine. All that it starts ends with it
	Prepare            string // before the command, only for a copy
	Command            string
	Box                []string // the words before the shell of Prepare and Command, only for a copy
	Limit              int      // seconds for Prepare and Command, only for a copy. It is bad after that, and its last line says so. 0 is none
}

// Own gives what is a copy's own where the holder NAME keeps a place in FOLDER: its files,
// and the HOME that it shares with the other copies of its project.
func Own(folder, name, project string) []string {
	return []string{
		filepath.Join(folder, name, "copy"),
		filepath.Join(folder, "home", fmt.Sprintf("%.6x", sha256.Sum256([]byte(project)))),
	}
}

// End is how a run has ended. A signal counts as in a shell, 128 and its number.
type End struct {
	Exit int
	Used Used
}

// Used is what a run has cost.
type Used struct {
	Took, Processor time.Duration
	Memory          int64 // of its largest process, in bytes
}

// patience is how long a holder may be silent. While somebody follows a run, it
// says something every ten seconds.
const patience = time.Minute

type question struct {
	Do   string
	N    number.N
	Job  *Job
	From int64
}

type answer struct {
	Error  string
	Token  string
	Free   float64
	Output int64 // so many bytes of the output come after this line
	End    *End
}

// Who gives a word that only this one holder has, and how many GB of disk are free
// where its folder lies. An error: none answers there within that time.
func Who(socket string, within time.Duration) (token string, free float64, err error) {
	a, err := once(socket, question{Do: "who"}, within)
	return a.Token, a.Free, err
}

// Begin starts the job. The same number again is the same run. A copy first ends
// what still runs in that place.
func Begin(socket string, job Job) error {
	_, err := once(socket, question{Do: "begin", Job: &job}, patience)
	return err
}

// Stop ends the run; Follow gives its end. A run that has ended stays as it is.
func Stop(socket string, n number.N) error {
	_, err := once(socket, question{Do: "stop", N: n}, patience)
	return err
}

// WaitTurn waits for a local turn to finish cleaning up after its holder is
// lost. It returns at once if the turn never started or predates this promise.
func WaitTurn(socket string, n number.N) error {
	output := filepath.Join(strings.TrimSuffix(socket, ".sock"), fmt.Sprintf("%d.output", n))
	file, err := os.Open(output)
	if errors.Is(err, os.ErrNotExist) {
		return nil // No helper was started.
	}
	if err != nil {
		return err
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH); err != nil {
		return fmt.Errorf("wait for turn %d: %w", n, err)
	}
	return nil
}

// Follow writes what is still missing of the run's output into the file output,
// until the run ends. After an error it can be called again. What is in the file
// has to be of this run: if a run is made again in another place, the file has to
// be removed before.
func Follow(socket string, n number.N, output string) (End, error) {
	file, err := os.OpenFile(output, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return End{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return End{}, err
	}
	c, err := ask(socket, question{Do: "follow", N: n, From: info.Size()}, patience)
	if err != nil {
		return End{}, err
	}
	defer c.Close()
	for {
		a, err := c.answer()
		if err != nil {
			return End{}, err
		}
		if a.End != nil {
			return *a.End, file.Close()
		}
		if _, err := io.CopyN(file, c.from, a.Output); err != nil {
			return End{}, err
		}
	}
}

type connection struct {
	net.Conn
	from     *bufio.Reader
	patience time.Duration
}

func once(socket string, q question, patience time.Duration) (answer, error) {
	c, err := ask(socket, q, patience)
	if err != nil {
		return answer{}, err
	}
	defer c.Close()
	return c.answer()
}

func ask(socket string, q question, patience time.Duration) (connection, error) {
	c, err := net.DialTimeout("unix", socket, patience)
	if err != nil {
		return connection{}, err
	}
	if err := json.NewEncoder(c).Encode(q); err != nil {
		c.Close()
		return connection{}, err
	}
	return connection{c, bufio.NewReader(c), patience}, nil
}

// answer reads one line. What comes after it also has to come in time.
func (c connection) answer() (answer, error) {
	var a answer
	if err := c.SetReadDeadline(time.Now().Add(c.patience)); err != nil {
		return a, err
	}
	line, err := c.from.ReadBytes('\n')
	if err != nil {
		return a, fmt.Errorf("the holder does not answer: %w", err)
	}
	if err := json.Unmarshal(line, &a); err != nil {
		return a, err
	}
	if a.Error != "" {
		return a, errors.New("the holder: " + a.Error)
	}
	return a, nil
}
