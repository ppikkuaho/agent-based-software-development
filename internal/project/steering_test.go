package project_test

import (
	"os"
	"testing"

	"gui2/internal/project"
)

func TestResetRequiresCompleteCurrentSteering(t *testing.T) {
	p := establish(t)
	before, err := p.ReadSteering()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p.Records.CurrentWork); err != nil {
		t.Fatal(err)
	}
	if got, err := project.ForRequest(p.Manager); err == nil || got != nil {
		t.Fatalf("partial reset: %+v, %v", got, err)
	}
	const edited = "# Current work\r\n\r\n- [ ] Verify ää\n"
	if err := os.WriteFile(p.Records.CurrentWork, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := project.ForRequest(p.Manager)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Charter != before.Charter || got.CurrentWork.Text != edited || got.CurrentWork.Revision == before.CurrentWork.Revision {
		t.Fatalf("incorrect reset: %+v", got)
	}
	other := p.Manager
	other.ID = "different conversation"
	if got, err := project.ForRequest(other); err != nil || got != nil {
		t.Fatalf("delivered another manager's context: %+v, %v", got, err)
	}
}
