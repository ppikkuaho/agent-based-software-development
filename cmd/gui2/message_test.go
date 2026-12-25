package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"gui2/internal/work"
)

// The list of what was sent stays short however long the messages are, and
// still says of each which it is, to whom, when and whether it was taken.
func TestSentGivesFirstLines(t *testing.T) {
	long := strings.Repeat("ö", 100)
	sent := []work.Message{
		{ID: 3, To: "a", Text: "\nWhich bound?\nThe order names two.", Sent: "noon", Accepted: "one"},
		{ID: 5, To: "b", Text: "Done.", Sent: "two", Problem: "project paused"},
		{ID: 6, To: "b", Text: long + "ö and more", Sent: "two"},
	}
	got, err := json.Marshal(firstLines(sent, false))
	want := `[{"Message":3,"To":"a","Sent":"noon","Accepted":"one","FirstLine":"Which bound?"},` +
		`{"Message":5,"To":"b","Sent":"two","Problem":"project paused","FirstLine":"Done."},` +
		`{"Message":6,"To":"b","Sent":"two","FirstLine":"` + long + `…"}]`
	if err != nil || string(got) != want {
		t.Fatal(string(got), err)
	}
	sent = append(make([]work.Message, 18), sent...)
	if last, all := firstLines(sent, false), firstLines(sent, true); len(last) != 20 || last[19].Message != 6 || len(all) != 21 {
		t.Fatal(len(last), last, len(all))
	}
}

// Protects: whoever calls it wrongly learns that nothing happened, and the call
// does not wait for a stdin that nobody closes.
func TestWrongMessageCallSaysNothingHappened(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	stdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = stdin }()
	unsent := func(form string) string {
		return "NOTHING WAS SENT: the text has to come on stdin, not behind the recipient. This form works:\ngui2 message " + form +
			" <<'EOF'\nyour text\nEOF\nSend it again before you wait for an answer."
	}
	const undone = "NOTHING WAS DONE: that is no call of gui2 message. The calls are: send RECIPIENT and reply MESSAGE, with the text on stdin; read MESSAGE; sent [all]; peers [all]. gui2 message --help explains them."
	for _, c := range []struct {
		want string
		args []string
	}{
		{unsent("send planner"), []string{"send", "planner", "text"}},
		{unsent("send RECIPIENT"), []string{"send"}},
		{unsent("send RECIPIENT"), []string{"send", ""}},
		{unsent("send RECIPIENT"), []string{"send", "a text", "more"}},
		{unsent("send RECIPIENT"), []string{"send", "a\ntext", "more"}},
		{unsent("reply 22"), []string{"reply", "22", "text"}},
		{unsent("reply MESSAGE"), []string{"reply"}},
		{unsent("reply MESSAGE"), []string{"reply", "Thank you"}},
		{unsent("reply MESSAGE"), []string{"reply", "planner"}},
		{undone, []string{"planner", "text"}},
		{undone, []string{"read"}},
		{undone, []string{"read", "1", "2"}},
		{undone, []string{"sent", "planner"}},
		{undone, []string{"peers", "all", "x"}},
	} {
		got := make(chan error, 1)
		go func() { got <- message(c.args) }()
		select {
		case err := <-got:
			if err == nil || err.Error() != c.want {
				t.Errorf("%q: %v", c.args, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%q waits for stdin", c.args)
		}
	}
}
