package sessions

import "testing"

// Protects against a message that an agent reads twice. In a real run every
// message that ended with a line break and began a turn stood in the
// conversation twice, because Freehand had dropped the break.
func TestMessageEndsWhereFreehandEndsIt(t *testing.T) {
	want := "[Agent message from planner · message 7]\n  first\n\nlast"
	if got := Attributed("planner", 7, 0, "  first\n\nlast \n\n"); got != want {
		t.Errorf("%q", got)
	}
}
