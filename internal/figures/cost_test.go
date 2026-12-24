package figures

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gui2/internal/project"
	"gui2/internal/work"
)

// Protects: a call that is priced wrongly, counted twice, or left out without a
// word looks like any other sum, and models are chosen by these.
func TestCost(t *testing.T) {
	home := t.TempDir()
	conversation := func(id, role, ticket string, lines ...string) work.Conversation {
		dir := filepath.Join(home, "sessions", id, "log")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return work.Conversation{Party: work.Party{Role: role}, Ticket: ticket, Session: &project.Session{Home: home, ID: id}}
	}
	used := func(model, tokens string) string {
		return `{"kind":"model_call","model":"` + model + `",` + tokens + `}`
	}
	const (
		opus, sonnet, haiku = "claude-opus-5-6", "claude-sonnet-5-6", "claude-haiku-5-5"
		million             = `"input_tokens":1000000,"cached_tokens":500000,"cache_write_tokens":250000,"output_tokens":100000` // Opus: 1+.1+2+2, Sonnet: half
	)
	manager := conversation("m", work.Manager, "", used(opus, million), used(opus, million), used(opus, million), used(opus, million),
		`{"kind":"cache_keepalive","ok":true,"input_tokens":1000000,"cached_tokens":1000000,"output_tokens":0}`) // 4*5.1+.2
	f := facts{History: work.History{
		Stages: []work.StageHistory{{Judged: time.Now()}, {}},
		Conversations: []work.Conversation{
			conversation("a1", work.Implementer, "a", used(opus, million+`,"cache_write_5m_tokens":200000,"cache_write_1h_tokens":50000`)), // 1+.1+1+.4+2
			conversation("a2", work.Implementer, "a", used(sonnet, million)),
			conversation("b", work.Implementer, "b", used(opus, million), used("new", `"input_tokens":70,"cached_tokens":30,"output_tokens":5`)),
			conversation("c", work.Implementer, "c", used(sonnet, million)),
			{Party: work.Party{Role: work.Implementer}, Ticket: "d"},
			conversation("q", work.CodeReview, "", used(haiku, `"input_tokens":100000,"cached_tokens":0,"output_tokens":100000`), used(haiku, `"input_tokens":200000,"cached_tokens":0,"output_tokens":100000`),
				used(haiku, `"input_tokens":0,"output_tokens":0`), "{"), // .01+.05 and .1+.25
		}}}
	for _, k := range []string{"a", "b", "c", "d"} {
		f.Tickets = append(f.Tickets, work.TicketHistory{Ticket: k, Kind: "part", Merged: k != "c"})
	}
	f.readCalls(*manager.Session)

	r := cost(f)
	want := []string{
		"all calls: $35.71, for each merged ticket $11.90, for each accepted stage $35.71 (cases: 11)",
		"manager: $20.60, for each merged ticket $6.87, for each accepted stage $20.60 (cases: 5)",
		"implementer: $14.70, for each merged ticket $4.90, for each accepted stage $14.70 (cases: 4)",
		"code-review: $0.41, for each merged ticket $0.14, for each accepted stage $0.41 (cases: 2)",
		"claude-opus-5-6: $30.20, for each merged ticket $10.07, for each accepted stage $30.20 (cases: 7)",
		"claude-sonnet-5-6: $5.10, for each merged ticket $1.70, for each accepted stage $5.10 (cases: 2)",
		"claude-haiku-5-5: $0.41, for each merged ticket $0.14, for each accepted stage $0.41 (cases: 2)",
	}
	if got := r.Values(nil); !slices.Equal(got, want) {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
	if got := r.Values([]string{"kind"}); !slices.Equal(got, []string{"US dollars for each merged ticket, its implementers only, part: 7.05 (cases: 1)"}) {
		t.Errorf("by kind: %q", got)
	}
	if f.models["a"] != opus {
		t.Errorf("the first implementer used %s", f.models["a"])
	}
	for _, m := range []string{
		"the calls of 1 conversations: its start was never confirmed",
		"1 lines of journals that cannot be read",
		"the price of the model new, so its 1 calls are left out: 70 tokens in, of these 30 from the cache, and 5 out",
		"the tokens of 1 calls,",
		"what 10 calls wrote to it",
		"the implementers of 2 merged tickets",
	} {
		if !strings.Contains(strings.Join(r.Missing, "\n"), m) {
			t.Errorf("%q is not in %q", m, r.Missing)
		}
	}

	want = []string{"steering, share of the cost: 0.58 (cases: 5)", "building, share of the cost: (cases: 4)", "checking, share of the cost: (cases: 2)"}
	if got := steering(f).Values(nil); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
