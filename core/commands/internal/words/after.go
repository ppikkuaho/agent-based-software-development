package words

import (
	"fmt"
	"strings"
	"time"

	"core/tracker"
)

// parseAfter reads `after [N...] [[DATE] TIME]`, or nothing.
func parseAfter(words []string, now time.Time) (after tracker.After, err error) {
	if len(words) == 0 {
		return after, nil
	}
	if words[0] != "after" || len(words) == 1 {
		return after, errForm
	}
	for i, word := range words[1:] {
		n := parseNumber(word)
		if n == 0 {
			after.Time, err = parseTime(words[1+i:], now)
			return after, err
		}
		after.Numbers = append(after.Numbers, n)
	}
	return after, nil
}

// parseTime reads `[DATE] TIME`. A TIME alone is the next time after now that the
// clock shows it.
func parseTime(words []string, now time.Time) (time.Time, error) {
	typed := strings.Join(words, " ")
	if t, err := time.ParseInLocation("2006-01-02 15:04", typed, now.Location()); err == nil {
		return t, nil
	}
	clock, err := time.Parse("15:04", typed)
	if err != nil {
		return time.Time{}, isNo("number and no [DATE] TIME", typed)
	}
	day := now.Day()
	for {
		t := time.Date(now.Year(), now.Month(), day, clock.Hour(), clock.Minute(), 0, 0, now.Location())
		if t.After(now) {
			return t, nil
		}
		day++
	}
}

// waits is empty if after is.
func waits(lead string, after tracker.After) string {
	var parts []string
	if len(after.Numbers) > 0 {
		parts = append(parts, strings.Trim(fmt.Sprint(after.Numbers), "[]"))
	}
	if !after.Time.IsZero() {
		parts = append(parts, when(after.Time))
	}
	if parts == nil {
		return ""
	}
	return lead + strings.Join(parts, ", ")
}
