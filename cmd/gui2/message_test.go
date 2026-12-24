package main

import (
	"encoding/json"
	"strings"
	"testing"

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
