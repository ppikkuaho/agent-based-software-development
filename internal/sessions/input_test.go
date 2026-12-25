package sessions

import "testing"

// Protects against words taken for those of another sender: in a real run typed
// text read as the end of an agent's message. Also against a message that stands
// in the conversation twice, because Freehand drops blanks at the end of what
// begins a turn and then does not find it.
func TestMessageSaysWhereItEnds(t *testing.T) {
	for _, c := range []struct {
		from             string
		message, replyTo int64
		want             string
	}{
		{"planner", 7, 3, "[Agent message from planner · message 7, reply to 3]\n  first\n\nlast\n[End of message 7]"},
		{"GUI 2", 8, 0, "[Message from GUI 2, not from an agent or the user · message 8]\n  first\n\nlast\n[End of message 8]"},
		{"GUI 2", 0, 0, "[Message from GUI 2, not from an agent or the user]\n  first\n\nlast \n\n"},
	} {
		if got := Attributed(c.from, c.message, c.replyTo, "  first\n\nlast \n\n"); got != c.want {
			t.Errorf("%q", got)
		}
	}
}
