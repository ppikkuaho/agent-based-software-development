package work_test

import (
	"encoding/json"
	"testing"

	"gui2/internal/work"
)

// An agent writes its report once: a list is as good as a text and is stored
// as one, and a refusal names the field.
func TestReportTakesTextOrList(t *testing.T) {
	for field, report := range map[string]func() any{
		"Checks":       func() any { return new(work.ReviewReport) },
		"Verification": func() any { return new(work.Report) },
	} {
		for given, want := range map[string]string{`"a\nb"`: "a\nb", `["a","b"]`: "a\nb", `7`: "", `["a",7]`: ""} {
			r := report()
			err := work.Refusal(r, json.Unmarshal([]byte(`{"`+field+`":`+given+`}`), r))
			if want == "" {
				if err == nil || err.Error() != field+" takes a text or a list of texts" {
					t.Fatal(given, err)
				}
				continue
			}
			stored, _ := json.Marshal(r)
			var read map[string]any
			if err != nil || json.Unmarshal(stored, &read) != nil || read[field] != want {
				t.Fatal(given, err, string(stored))
			}
		}
	}
}
