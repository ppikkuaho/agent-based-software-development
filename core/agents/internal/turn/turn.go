// Package turn knows the harness: what is special about each role, what a turn finds
// in its environment, how a message gets into a conversation, and which login is
// gone. The other side of it is the program core-freehand.
package turn

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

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
func (t Turns) Command(agent string, role Role, box []string) string {
	return t.begin(agent, role, box) + quoted("core-freehand", role.Model, role.Effort)
}

// Own is the place of the agent's conversation.
func (t Turns) Own(agent, generation string) string {
	return filepath.Join(t.home, generation, "sessions", agent)
}

// begin is how the line of a turn and that of a window begin. turn.py puts the words of
// box before each command of the agent, and before nothing else: the login is not in it.
func (t Turns) begin(agent string, role Role, box []string) string {
	words := []string{"HOME=" + os.Getenv("HOME"), "USER=local", "LOGNAME=local", "TMPDIR=" + os.TempDir()}
	words = append(words, t.env...)
	words = append(words, "CORE_AGENT="+agent, "FREEHAND_HOME="+filepath.Join(t.home, role.Generation),
		"CLAUDE_CODE_PROMPT_CACHE_TTL="+role.Cache)
	if role.Limit != 0 {
		words = append(words, fmt.Sprint("CORE_SHORTEN_AT=", role.Limit))
	}
	if role.Window { // in every turn: with other tools the whole conversation would be read anew
		words = append(words, "CORE_WINDOW=1")
	}
	if box != nil {
		list, _ := json.Marshal(box) // Strings always go.
		words = append(words, "CORE_BOX="+string(list))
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

// Index gives each named document's byte range in the text, [0,0] for a path in files.
type Index map[string][2]int

// Put lays a message into the agent's inbox, unless it has been there already.
// The turn takes the lowest number first.
// The paths in files are read with the message in the agent's folder.
func (t Turns) Put(agent string, n number.N, text string, files []string, index Index) {
	t.put(t.file(agent, n), agent, n, text, files, index)
}

// PutQuiet is Put for a message that is heard like any other, but is no reason for a
// turn to begin or to go on. Until it is heard, another text takes the place of the one there.
func (t Turns) PutQuiet(agent string, n number.N, text string) {
	t.put(t.file(agent, n)+".quiet", agent, n, text, nil, nil)
}

func (t Turns) put(file, agent string, n number.N, text string, files []string, index Index) {
	// In this order: the turn may rename the file between the two questions.
	before, err := os.ReadFile(file)
	if err == nil && string(before) == text || err != nil && t.Heard(agent, n) {
		return
	}
	if len(files) > 0 {
		place(file+".files", strings.Join(files, "\n")) // before the turn can see the message
	}
	if len(index) > 0 {
		data, _ := json.Marshal(index) // only strings and integers
		place(file+".index", string(data))
	}
	place(file, text)
}

// Front lays down what begins the agent's conversation, in place of what was
// there, and the paths whose text belongs behind it.
func (t Turns) Front(agent, generation, front string, files []string, index Index) {
	own := t.Own(agent, generation)
	must(os.MkdirAll(own, 0700))
	lock, err := os.OpenFile(filepath.Join(own, "front.lock"), os.O_CREATE|os.O_WRONLY, 0600)
	must(err)
	defer lock.Close()
	must(syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)) // a turn reads all three together
	data, _ := json.Marshal(index)                       // an older writer can replace front without its index
	place(filepath.Join(own, "front.index"), fmt.Sprintf("%x\n%s", sha256.Sum256([]byte(front)), data))
	place(filepath.Join(own, "files"), strings.Join(files, "\n"))
	place(filepath.Join(own, "front"), front) // last: where it is, files is there too
}

// Heard says whether the conversation has the message.
func (t Turns) Heard(agent string, n number.N) bool { return exists(t.file(agent, n) + ".heard") }

func (t Turns) file(agent string, n number.N) string {
	return filepath.Join(t.Own(agent, ""), "inbox", fmt.Sprint(n)) // one inbox across generations, also on the way back
}

// logins has for each login the file that turn.py renews about once a minute while the
// maker refuses it, and what the person is told then, in words that the user approved.
var logins = []struct{ file, gone string }{
	{"no-login", "GUI 2's Claude login has run out, and its agents are waiting. Tell Claude Code to sign GUI 2 in again."},
}

// LoginsGone gives for each login that is gone what to tell the person.
func (t Turns) LoginsGone() (words []string) {
	for _, login := range logins {
		file, err := os.Stat(filepath.Join(t.home, login.file))
		if err == nil && time.Since(file.ModTime()) < 2*time.Minute { // nobody clears it away, it gets old
			words = append(words, login.gone)
		}
	}
	return words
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
