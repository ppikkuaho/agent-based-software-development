package sessions

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gui2/internal/project"
)

// The figures take the cause of a lost cache, and where a turn begins and ends,
// from the order of these events. Freehand marks only some ends, so an event
// that is missing, invented or misplaced would show as another cause. A message
// of an agent that counts as typed would look like help from outside.
func TestJournalGivesCallsAndWhatStandsBetweenThem(t *testing.T) {
	ref := project.Session{Home: t.TempDir(), ID: "one"}
	log := filepath.Join(ref.Home, "sessions", ref.ID, "log")
	if err := os.MkdirAll(log, 0700); err != nil {
		t.Fatal(err)
	}
	const text = `{"ts":1,"kind":"user","queued":true,"text":"Go"}
{"ts":5.5,"kind":"model_call","model":"m","status":"completed","latency_s":3.5,"input_tokens":100,"cached_tokens":40,"cache_write_tokens":50,"cache_write_5m_tokens":0,"cache_write_1h_tokens":50,"output_tokens":5}
{"ts":6,"kind":"assistant"}
{"ts":6,"kind":"tool_call","tool":"bash","args":"{\"command\": \"one\"}"}
{"ts":6,"kind":"tool_call","tool":"bash","args":"{\"command\": \"two\"}"}
{"ts":7,"kind":"cache_keepalive","ok":true,"input_tokens":100,"cached_tokens":100,"output_tokens":0}
{"ts":7,"kind":"cache_keepalive","ok":false,"status":500}
{"ts":7.5,"kind":"tool_result","tool":"bash","exit_code":-9}
{"ts":7.6,"kind":"tool_call","tool":"save_steering","args":"{}"}
{"ts":7.7,"kind":"tool_result","tool":"save_steering","exit_code":0}
{"ts":8,"kind":"transcript_edit","when":"mid-turn","tokens_before":100,"tokens_after_est":60}
{"ts":8,"kind":"transcript_edit","when":"mid-turn","tokens_before":60,"tokens_after_est":90}
{"ts":8,"kind":"user","queued":true,"images":0,"text":"typed"}
{"ts":8,"kind":"user","queued":true,"steered":true,"text":"typed"}
{"ts":8,"kind":"user","queued":true,"text":"This is the whole file as it is now"}
{"ts":9,"kind":"model_call","purpose":"compaction","input_tokens":70,"cached_tokens":0,"cache_write_tokens":50,"output_tokens":7}
{"ts":10,"kind":"compaction","tokens_before":70}
{"ts":11,"kind":"model_call","status":"incomplete","input_tokens":0,"cached_tokens":0,"output_tokens":0}
{"ts":11,"kind":"assistant"}
{"ts":12,"kind":"model_call","status":"completed","input_tokens":0,"cached_tokens":0,"output_tokens":0}
{"ts":12,"kind":"assistant"}
{"ts":13,"kind":"finish","status":"done"}
{"ts":14,"kind":"user","context_only":true}
{"ts":15,"kind":"transcript_edit","when":"between turns","tokens_before":90,"tokens_after_est":10}
{"ts":16,"kind":"user","images":0}
not a record
{"ts":17,"kind":"turn_end","status":"error"}
{"ts":18,"kind":"user","images":0,"text":"[Agent message from planner · message 3]\nyes"}
{"ts":19,"kind":"interrupt"}
{"ts":20,"kind":"user","images":0,"text":"<context>\n[a]\n</context>\n\n[Message from GUI 2, not from an agent or the user · message 4]\ngo"}
{"ts":21,"kind":"assistant"}
{"ts":22,"kind":"user","images":0,"text":"<context>\n[a]\n</context>\n\ntyped"}
{"ts":23,"kind":"assistant"}
`
	if err := os.WriteFile(filepath.Join(log, "journal.jsonl"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	at := func(s float64) time.Time { return time.UnixMilli(int64(s * 1000)) }
	written := int64(50)
	want := Journal{Unreadable: 1, Typed: make([]time.Time, 4), Events: []Event{
		{Kind: TurnBegan, At: at(1), Text: "Go"},
		{Kind: Called, At: at(5.5), Call: &Call{Sent: at(2), Model: "m", Tokens: &Tokens{Input: 100, Cached: 40, Written: &written, Apart: &Writes{Hour: 50}, Output: 5}}},
		{Kind: Refreshed, At: at(7), Call: &Call{Tokens: &Tokens{Input: 100, Cached: 100}}},
		{Kind: Ran, At: at(7.5), Failed: true, Text: "two"},
		{Kind: Ran, At: at(7.7), Text: "save_steering"},
		{Kind: Shortened, At: at(8)},
		{Kind: Called, At: at(9), Call: &Call{Compaction: true, Tokens: &Tokens{Input: 70, Written: &written, Output: 7}}},
		{Kind: Compacted, At: at(10)},
		{Kind: Called, At: at(11), Call: &Call{}},
		{Kind: Called, At: at(12), Call: &Call{}},
		{Kind: TurnEnded, At: at(13)},
		{Kind: TurnBegan, At: at(16)},
		{Kind: TurnEnded, At: at(17), Failed: true},
		{Kind: TurnBegan, At: at(18), Text: "[Agent message from planner · message 3]\nyes"},
		{Kind: TurnEnded, At: at(19)},
		{Kind: TurnBegan, At: at(20), Text: "<context>\n[a]\n</context>\n\n[Message from GUI 2, not from an agent or the user · message 4]\ngo"},
		{Kind: TurnEnded, At: at(21)},
		{Kind: TurnBegan, At: at(22), Text: "<context>\n[a]\n</context>\n\ntyped"},
		{Kind: TurnEnded, At: at(23)},
	}}
	got, err := ReadJournal(ref)
	if err != nil || got.Unreadable != want.Unreadable || len(got.Typed) != len(want.Typed) || len(got.Events) != len(want.Events) {
		t.Fatalf("got %+v %v", got, err)
	}
	for i := range want.Events {
		if !reflect.DeepEqual(got.Events[i], want.Events[i]) {
			t.Errorf("event %d: got %+v %+v, want %+v", i, got.Events[i], got.Events[i].Call, want.Events[i])
		}
	}
}
