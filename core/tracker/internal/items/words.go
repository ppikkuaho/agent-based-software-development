package items

import (
	"fmt"
	"strings"

	"core/number"
)

// message is what whoever gets an item is told. The manager reads in the head
// which items are for the person. from is what it comes from, by who passed it on;
// if somebody else opened it, the head names him too.
func message(r record, from, by, text string) string {
	if r.With == Person {
		from += " for " + Person
	}
	if r.Opener != by {
		from += ", opened by " + r.Opener
	}
	if r.Effort != "" {
		from += ", builder: " + string(r.Effort)
	}
	return fmt.Sprintf("%d from %s\n\n%s", r.N, from, text)
}

// sender is who passed the item on, and the numbers that it has waited for.
func sender(r record) string {
	if len(r.Waited) == 0 {
		return r.From
	}
	return r.From + " after " + strings.Trim(fmt.Sprint(r.Waited), "[]")
}

func taken(n number.N, reason string) string {
	return fmt.Sprintf("Ticket %d was taken from you: “%s”. Nothing more is needed on it.", n, reason)
}

// dropped is what whoever opened an item is told when somebody else has dropped it.
func dropped(r record) string {
	return fmt.Sprintf("Ticket %d, which you opened, was dropped by %s: “%s”.", r.N, r.From, r.Reason)
}

// added is the text of an item with what somebody wrote when he passed it on,
// below his name: a heading at its start stays one.
func added(text, by, more string) string { return fmt.Sprintf("%s\n\n%s:\n%s", text, by, more) }

// stands refuses to move an item: it says how the item stands.
func stands(n number.N, how string) string { return fmt.Sprintf("%d is %s", n, how) }

// about is why something still waits for a number.
func about(n number.N, fact string) string { return fmt.Sprintf("%d: %s", n, fact) }

// Nobody refuses a name that is no agent and no role of the project.
type Nobody string

func (n Nobody) Error() string {
	return fmt.Sprintf("Nobody is called %s here. Nothing was done.", string(n))
}

// noItem refuses to move what is no item.
func noItem(n number.N) error { return fmt.Errorf("There is no item %d.", n) }

// placesTaken is why an order waits that waits for nothing else.
func placesTaken(taken, orders int) string {
	return fmt.Sprintf("Builder places taken: %d of %d.", taken, orders)
}
