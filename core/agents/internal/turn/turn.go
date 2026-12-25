// Package turn knows the harness: which model each role has, what a turn finds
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

// models has the model and the effort of each role; other is for all the rest.
var (
	models = map[string][]string{
		"builder":     {"claude-opus-5-6", "medium"},
		"coordinator": {"claude-opus-5-6", "medium"},
	}
	other = []string{"claude-opus-5-6", "high"}
)

// Command is the line for a turn, run in the agent's folder. The same line begins
// a conversation, continues it, and goes on after a break.
func (t Turns) Command(agent, role string) string {
	words := []string{"HOME=" + os.Getenv("HOME"), "USER=local", "LOGNAME=local"}
	words = append(words, t.env...)
	words = append(words, "CORE_AGENT="+agent, "FREEHAND_HOME="+t.home, "CLAUDE_CODE_PROMPT_CACHE_TTL=1h", "core-freehand")
	model, ok := models[role]
	if !ok {
		model = other
	}
	line := "env -i"
	for _, word := range append(words, model...) {
		line += " '" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return line
}

// Put lays a message into the agent's inbox, unless it has been there already.
// The turn takes the lowest number first.
func (t Turns) Put(agent string, n number.N, text string) {
	// In this order: the turn may rename the file between the two questions.
	if exists(t.file(agent, n)) || t.Heard(agent, n) {
		return
	}
	inbox := filepath.Dir(t.file(agent, n))
	must(os.MkdirAll(inbox, 0700))
	part := inbox + ".part"
	must(write(part, text))
	must(os.Rename(part, t.file(agent, n)))
}

// Heard says whether the conversation has the message.
func (t Turns) Heard(agent string, n number.N) bool { return exists(t.file(agent, n) + ".heard") }

func (t Turns) file(agent string, n number.N) string {
	return filepath.Join(t.home, "sessions", agent, "inbox", fmt.Sprint(n))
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
