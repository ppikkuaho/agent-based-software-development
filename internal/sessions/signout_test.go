package sessions_test

import (
	"testing"

	"gui2/internal/sessions"
)

func TestReceiptReference(t *testing.T) {
	for _, tc := range []struct {
		status, reply string
		want          bool
	}{
		{"done", "Submitted Label #1, revision abc123 (run-7).", true},
		{"replied", `{"Revision":"abc123","Run":"run-7"}`, true},
		{"done", "", false},
		{"done", "Checked abc123", false},
		{"done", "abc1234 run-7", false},
		{"done", "abc123 run-70", false},
		{"failed", "abc123 run-7", false},
	} {
		out := sessions.Outcome{Status: tc.status, Summary: tc.reply}
		if got := sessions.ReferencesCheck(out, "abc123", "run-7"); got != tc.want {
			t.Errorf("%s %q: receipt reference = %t", tc.status, tc.reply, got)
		}
	}
}
