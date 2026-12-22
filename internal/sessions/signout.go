package sessions

import (
	"slices"
	"strings"
	"unicode"
)

// ReferencesCheck is a follow-up signal, not proof of submission. Work has
// already returned the receipt for this attempt. Leave the meaning of the
// final message to its recipient, regardless of how the worker formats it.
func ReferencesCheck(out Outcome, revision, run string) bool {
	if out.Status != "done" && out.Status != "replied" {
		return false
	}
	ids := strings.FieldsFunc(out.Summary, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-'
	})
	return slices.Contains(ids, revision) && slices.Contains(ids, run)
}
