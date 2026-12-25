package items

import (
	"fmt"

	"core/number"
)

// message is what whoever gets an item is told. why is empty, or the reason for
// which the item came back.
func message(n number.N, from, text, why string) string {
	told := fmt.Sprintf("%d from %s\n\n%s", n, from, text)
	if why != "" {
		told += "\n\n" + why
	}
	return told
}

func taken(n number.N, reason string) string {
	return fmt.Sprintf("Ticket %d was taken from you: “%s”. Nothing more is needed on it.", n, reason)
}

// added is the text of an item with what somebody wrote when he passed it on.
func added(text, by, more string) string { return fmt.Sprintf("%s\n\n%s: %s", text, by, more) }

// about is one fact about a number: a refusal, or why something still waits.
func about(n number.N, fact string) string { return fmt.Sprintf("%d: %s", n, fact) }

// placesTaken is why an order waits that waits for nothing else.
func placesTaken(taken, orders int) string {
	return fmt.Sprintf("Implementer places taken: %d of %d.", taken, orders)
}
