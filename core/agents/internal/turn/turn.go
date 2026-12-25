// Package turn knows the harness: what each role runs with, what a turn finds
// in its environment, and how a message gets into a conversation. The other side
// of it is the program core-freehand.
package turn

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"core/number"
)

// Turns knows where the conversations lie, and what the agents' commands get.
type Turns struct {
	home string
	env  []string
}

// New keeps the conversations in home. env is what an agent's commands need to
// reach this program.
func New(home string, env []string) Turns { return Turns{home, env} }

// Command is the line for a turn, run in the agent's folder. The same line begins
// a conversation, continues it, and goes on after a break.
func (t Turns) Command(agent string, role Role) string {
	return t.begin(agent, role) + quoted("core-freehand", role.Model, role.Effort)
}

// begin is how the line of a turn and that of a window begin.
func (t Turns) begin(agent string, role Role) string {
	words := []string{"HOME=" + os.Getenv("HOME"), "USER=local", "LOGNAME=local"}
	words = append(words, t.env...)
	words = append(words, "CORE_AGENT="+agent, "FREEHAND_HOME="+t.home, "CLAUDE_CODE_PROMPT_CACHE_TTL="+role.Cache)
	if role.Limit != 0 {
		words = append(words, fmt.Sprint("CORE_SHORTEN_AT=", role.Limit))
	}
	if role.Window { // in every turn: with other tools the whole conversation would be read anew
		words = append(words, "CORE_WINDOW=1")
	}
	return "env -i" + quoted(words...)
}

// quoted gives the words for a shell, with a space before each.
func quoted(words ...string) (line string) {
	for _, word := range words {
		line += " '" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return line
}

// Put lays a message into the agent's inbox, unless it has been there already.
// The turn takes the lowest number first. A quiet one is heard like any other, but
// it is no reason for a turn to begin or to go on.
func (t Turns) Put(agent string, n number.N, text string, quiet bool) {
	file := t.file(agent, n)
	if quiet {
		file += ".quiet"
	}
	// In this order: the turn may rename the file between the two questions.
	if exists(file) || t.Heard(agent, n) {
		return
	}
	place(file, text)
}

// Front lays down what begins the agent's conversation, in place of what was
// there, and the paths whose text belongs behind it.
func (t Turns) Front(agent, front string, files []string) {
	place(filepath.Join(filepath.Dir(t.front(agent)), "files"), strings.Join(files, "\n"))
	place(t.front(agent), front) // last: where it is, files is there too
}

// HasFront says whether there is one. An agent of an earlier version has none.
func (t Turns) HasFront(agent string) bool { return exists(t.front(agent)) }

func (t Turns) front(agent string) string { return filepath.Join(t.home, "sessions", agent, "front") }

// Heard says whether the conversation has the message.
func (t Turns) Heard(agent string, n number.N) bool { return exists(t.file(agent, n) + ".heard") }

func (t Turns) file(agent string, n number.N) string {
	return filepath.Join(t.home, "sessions", agent, "inbox", fmt.Sprint(n))
}

// place puts a whole file at the path, never a part of one. The part lies beside
// the folder: a turn looks through its inbox at any time.
func place(path, text string) {
	folder := filepath.Dir(path)
	must(os.MkdirAll(folder, 0700))
	must(write(folder+".part", text))
	must(os.Rename(folder+".part", path))
}

// write returns once the text is on the disk. Otherwise a crash of the Mac could
// leave an empty file under the message's name, and the message would be lost.
func write(path, text string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	return errors.Join(err, file.Sync(), file.Close())
}

func exists(path string) bool {
	_, err := os.Stat(path)
	if !errors.Is(err, fs.ErrNotExist) {
		must(err)
	}
	return err == nil
}

// must ends the program if a message cannot be brought, like a record that cannot
// be written.
func must(err error) {
	if err != nil {
		panic(fmt.Sprintf("agents: cannot bring a message: %v", err))
	}
}
