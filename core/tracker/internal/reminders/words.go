package reminders

import (
	"fmt"
	"strings"

	"core/number"
)

// woken is the message of a wake: its text as it was given, and below it what
// turned bad.
func woken(text, bad string) string {
	if bad == "" {
		return text
	}
	return text + "\n\n" + bad
}

// stopped reminds an agent of the items that it still has.
func stopped(open []number.N) string {
	list := strings.ReplaceAll(strings.Trim(fmt.Sprint(open), "[]"), " ", ", ")
	return fmt.Sprintf("You stopped, and your assignment is still open: %s. If you need an answer first, "+
		"ask with core tell. If you cannot go on, tell the coordinator why.", list)
}

// stoppedAgain tells the coordinator why it has the item. ended is what the agent
// said last.
func stoppedAgain(n number.N, ended string) string {
	return fmt.Sprintf("The agent on %d stopped again before it was finished. "+
		"Nobody else has been started.\n\n%s", n, ended)
}
