package sessions

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// SignedOut compares the final reply with the expected receipt. A particular
// blocker is for the responsible role to assess, not inferred from exit zero.
func SignedOut(out Outcome, expected any) bool {
	if out.Status != "done" && out.Status != "replied" {
		return false
	}
	data, err := json.Marshal(expected)
	if err != nil {
		return false
	}
	reply := strings.TrimSpace(out.Summary)
	// dev submit prints one JSON line. A report may precede that line,
	// but never search backward past a later statement or strip a quote.
	last := reply[strings.LastIndexByte(reply, '\n')+1:]
	if strings.HasPrefix(last, "{") {
		reply = last
	}
	if strings.HasPrefix(reply, "{") {
		var got, want any
		return json.Unmarshal(data, &want) == nil && json.Unmarshal([]byte(reply), &got) == nil && reflect.DeepEqual(got, want)
	}
	return finalReceipt(reply, data)
}

// The implementer can end a report with a formatted receipt rather than
// echoing the whole submission JSON. Compare a complete final block, not
// tokens found somewhere in the discussion or in a quoted tool response.
func finalReceipt(reply string, data []byte) bool {
	var r struct {
		Ticket, Revision, Run, Submitted string
		Number                           int
		Report                           struct{ OpenIssues string }
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Number < 1 {
		return false
	}
	for _, field := range []string{r.Ticket, r.Revision, r.Run, r.Submitted} {
		if field == "" || strings.ContainsAny(field, "`\r\n") {
			return false
		}
	}
	const heading = "**Submission receipt**\n"
	before, body, found := strings.Cut(strings.ReplaceAll(reply, "\r\n", "\n"), heading)
	if !found || (before != "" && !strings.HasSuffix(before, "\n\n")) {
		return false
	}
	// Ticket and attempt uniquely identify the stored submission. Verify its
	// full revision and check too. Optional details must agree when present.
	seen := make(map[string]bool)
	for _, line := range strings.Split(body, "\n") {
		label, value, ok := strings.Cut(line, ": ")
		if !ok {
			return false
		}
		if label == "- Check" || label == "- Check run" {
			label = "- Run"
		}
		if seen[label] {
			return false
		}
		seen[label] = true
		switch label {
		case "- Ticket":
			attempt := fmt.Sprintf(" #%d", r.Number)
			quoted := "`" + r.Ticket + "`"
			ok = value == r.Ticket+attempt || value == quoted+attempt || value == quoted+fmt.Sprintf(", attempt %d", r.Number)
		case "- Commit":
			ok = value == "`"+r.Revision+"`"
		case "- Run":
			ok = strings.TrimSuffix(value, " — PASS") == "`"+r.Run+"`"
		case "- Submitted":
			ok = value == "`"+r.Submitted+"`"
		case "- Open issues":
			ok = value == r.Report.OpenIssues
		case "- Status":
			ok = value == "Submitted successfully."
		default:
			return false
		}
		if !ok {
			return false
		}
	}
	return seen["- Ticket"] && seen["- Commit"] && seen["- Run"] && (seen["- Submitted"] || seen["- Status"])
}
