package sessions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"gui2/internal/project"
)

// Attributed is what the recipient reads, as if someone had typed it. Only
// this line, never the body, says who sent it. The reference is unique in the
// project, so the exact text also shows whether a conversation already has it.
// A notice from GUI 2 itself is no agent's word and says so.
func Attributed(from string, message, replyTo int64, text string) string {
	ref := fmt.Sprintf("message %d", message)
	if replyTo != 0 {
		ref += fmt.Sprintf(", reply to %d", replyTo)
	}
	if from == "GUI 2" {
		return fmt.Sprintf("[Message from GUI 2, not from an agent or the user · %s]\n%s", ref, text)
	}
	return fmt.Sprintf("[Agent message from %s · %s]\n%s", from, ref, text)
}

func inputPipe(ref project.Session) string {
	return filepath.Join(ref.Home, "sessions", ref.ID, ".state", "gui2-input")
}

// ListenInput lets the live owner of an idle conversation learn that it has
// input. The signal carries nothing; what is pending stays in Work. Listen
// before looking, so nothing sent in between is missed.
func ListenInput(ref project.Session) (*os.File, error) {
	name := inputPipe(ref)
	if err := syscall.Mkfifo(name, 0600); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		return nil, errors.New("unexpected object at session input path")
	}
	return os.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW, 0)
}

// SignalInput fails when nobody is listening. A full pipe already says enough.
func SignalInput(ref project.Session) error {
	f, err := os.OpenFile(inputPipe(ref), os.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write([]byte{'\n'}); errors.Is(err, syscall.EAGAIN) {
		return nil
	}
	return err
}
