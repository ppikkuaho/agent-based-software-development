package sessions_test

import (
	"encoding/json"
	"strings"
	"testing"

	"gui2/internal/sessions"
	"gui2/internal/work"
)

func TestFinalReceipt(t *testing.T) {
	r := work.Receipt{Submission: work.Submission{
		Attempt: work.Attempt{Ticket: "Label", Number: 1}, Revision: "abc123", Run: "run-7",
		Report: work.Report{OpenIssues: "None known."},
	}, Submitted: "2026-12-22T12:00:00+02:00"}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	const block = "**Submission receipt**\n- Ticket: `Label` #1\n- Commit: `abc123`\n- Check: `run-7`\n- Submitted: `2026-12-22T12:00:00+02:00`\n- Open issues: None known."
	const namedAttempt = "**Submission receipt**\n- Ticket: `Label`, attempt 1\n- Commit: `abc123`\n- Check run: `run-7`\n- Submitted: `2026-12-22T12:00:00+02:00`"
	for _, tc := range []struct {
		name, reply string
		ok          bool
	}{
		{"complete JSON", string(data), true},
		{"terminal JSON", "Checked the change.\n\n" + string(data), true},
		{"quoted JSON", "Earlier result:\n\n> " + string(data), false},
		{"later JSON blocker", "Checked the change.\n\n" + string(data) + "\nBlocked: still pending.", false},
		{"terminal Markdown", "Checked both cases.\n\n" + block, true},
		{"named attempt", "Submitted **Label**.\n\n" + namedAttempt, true},
		{"wrong named attempt", strings.Replace(namedAttempt, "attempt 1", "attempt 10", 1), false},
		{"duplicate check run", namedAttempt + "\n- Check: `run-7`", false},
		{"later named blocker", namedAttempt + "\nBlocked: not submitted.", false},
		{"other ticket", strings.Replace(block, "Label", "Other", 1), false},
		{"other attempt", strings.Replace(block, "#1", "#10", 1), false},
		{"different commit", strings.Replace(block, "abc123", "abc1234", 1), false},
		{"different check", strings.Replace(block, "run-7", "run-8", 1), false},
		{"different time", strings.Replace(block, "12:00", "12:01", 1), false},
		{"missing check", strings.Split(block, "- Check:")[0], false},
		{"submitted status", "**Submission receipt**\n- Ticket: Label #1\n- Commit: `abc123`\n- Run: `run-7` — PASS\n- Status: Submitted successfully.", true},
		{"contradictory status", block + "\n- Status: Not submitted.", false},
		{"duplicate check", block + "\n- Run: `run-7`", false},
		{"quoted", "> " + strings.ReplaceAll(block, "\n", "\n> "), false},
		{"later blocker", block + "\n\nBlocked: could not submit.", false},
		{"conflicting attempt", block + "\n- Ticket: `Label` #2", false},
		{"different issues", strings.Replace(block, "None known.", "Still blocked.", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := sessions.Outcome{Status: "done", Summary: tc.reply}
			if sessions.SignedOut(out, &r) != tc.ok {
				t.Errorf("expected sign-out %t", tc.ok)
			}
			out.Status = "failed"
			if sessions.SignedOut(out, &r) {
				t.Error("failed worker signed out")
			}
		})
	}
}
