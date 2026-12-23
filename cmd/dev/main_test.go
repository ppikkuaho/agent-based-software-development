package main

import (
	"strings"
	"testing"

	"gui2/internal/work"
)

// A key that is dropped looks like a successful submission, and the first
// submission is final.
func TestReportKeepsOrRefusesText(t *testing.T) {
	if _, err := report([]byte(`{"Changes":"edit","Limitations":"macOS only"}`)); err == nil || !strings.Contains(err.Error(), "Limitations") {
		t.Fatal("unknown key not named", err)
	}
	if r, err := report([]byte(`{"Changes":"edit","Limits":"macOS only"}`)); err != nil || r != (work.Report{Changes: "edit", Limits: "macOS only"}) {
		t.Fatal(r, err)
	}
}
