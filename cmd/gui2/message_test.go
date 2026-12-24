package main

import (
	"encoding/json"
	"testing"

	"gui2/internal/work"
)

// The list of what was sent stays short however long the messages are, and
// still says of each which it is, to whom, when and whether it was taken.
func TestSentGivesFirstLines(t *testing.T) {
	got, err := json.Marshal(firstLines([]work.Message{
		{ID: 3, To: "a", Text: "\nWhich bound?\nThe order names two.", Sent: "noon", Accepted: "one"},
		{ID: 5, To: "b", Text: "Done.", Sent: "two", Problem: "project paused"},
	}))
	want := `[{"Message":3,"To":"a","Sent":"noon","Accepted":"one","FirstLine":"Which bound?"},` +
		`{"Message":5,"To":"b","Sent":"two","Problem":"project paused","FirstLine":"Done."}]`
	if err != nil || string(got) != want {
		t.Fatal(string(got), err)
	}
}
