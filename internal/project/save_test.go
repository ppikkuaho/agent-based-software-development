package project_test

import (
	"errors"
	"os"
	"testing"

	"gui2/internal/project"
)

func TestSaveRequiresAuthorsBaseAndRetainsConflict(t *testing.T) {
	p := establish(t)
	before, err := p.ReadSteering()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Records.Charter, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	// A background read must not silently advance the author's known base.
	after, err := p.ReadSteering()
	if err != nil {
		t.Fatal(err)
	}
	checkConflict := func(err error, proposed string) {
		t.Helper()
		var conflict *project.Conflict
		if !errors.As(err, &conflict) {
			t.Fatalf("want conflict, got %v", err)
		}
		if data, err := os.ReadFile(conflict.Proposal); err != nil || string(data) != proposed {
			t.Fatalf("losing proposal: %q, %v", data, err)
		}
	}
	_, err = p.Save(before.Charter, "unseen edit")
	checkConflict(err, "unseen edit")
	if data, err := os.ReadFile(p.Records.Charter); err != nil || string(data) != "external" {
		t.Fatalf("user edit: %q, %v", data, err)
	}
	type outcome struct {
		proposed string
		written  project.Document
		err      error
	}
	results := make(chan outcome)
	for _, text := range []string{"reconsidered", "competing save"} {
		go func() { d, err := p.Save(after.Charter, text); results <- outcome{text, d, err} }()
	}
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	checkConflict(loser.err, loser.proposed)
	live, err := p.ReadSteering()
	if err != nil {
		t.Fatal(err)
	}
	if winner.err != nil || winner.written != live.Charter || live.Charter.Text != winner.proposed {
		t.Fatalf("save result %+v does not identify %v", winner, live.Charter)
	}
}
