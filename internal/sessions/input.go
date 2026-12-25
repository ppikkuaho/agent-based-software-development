package sessions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"

	"gui2/internal/project"
)

// Attributed is what the recipient reads, as if someone had typed it. Only
// this line, never the body, says who sent it. The reference is unique in the
// project, so the exact text also shows whether a conversation already has it.
// A notice from GUI 2 itself is no agent's word and says so. The last line shows
// the reader where the message ends when typed text or another one follows.
func Attributed(from string, message, replyTo int64, text string) string {
	if message == 0 { // Not in Work: only a running manager is told, and nothing is pending.
		return "[Message from GUI 2, not from an agent or the user]\n" + text
	}
	ref := fmt.Sprintf("message %d", message)
	if replyTo != 0 {
		ref += fmt.Sprintf(", reply to %d", replyTo)
	}
	head := "Agent message from " + from
	if from == "GUI 2" {
		head = "Message from GUI 2, not from an agent or the user"
	}
	return fmt.Sprintf("[%s · %s]\n%s\n[End of message %d]", head, ref, strings.TrimRightFunc(text, unicode.IsSpace), message)
}

// isMessage says that a text is from Attributed. Freehand puts its own context
// before the first text of a conversation.
func isMessage(text string) bool {
	if strings.HasPrefix(text, "<context>\n") {
		_, text, _ = strings.Cut(text, "\n</context>\n\n")
	}
	return strings.HasPrefix(text, "[Agent message from ") || strings.HasPrefix(text, "[Message from GUI 2, ")
}

func inputPipe(ref project.Session) string {
	return filepath.Join(ref.Home, "sessions", ref.ID, ".state", "gui2-input")
}

// SignalReturn tells an open window that a person came back to it.
func SignalReturn(ref project.Session) error { return signal(ref, 'r') }

// signalEnd asks an open window to end if its manager has nothing to do and
// nothing is typed. Any signal after it, such as a return, takes it back.
func signalEnd(ref project.Session) error { return signal(ref, 'e') }

// SignalInput tells an open window that its conversation has input. The signal
// carries nothing; what is pending stays in Work. It fails when nobody is
// listening. A full pipe already says enough.
func SignalInput(ref project.Session) error { return signal(ref, '\n') }

func signal(ref project.Session, kind byte) error {
	f, err := os.OpenFile(inputPipe(ref), os.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Write([]byte{kind}); errors.Is(err, syscall.EAGAIN) {
		return nil
	}
	return err
}
