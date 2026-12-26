package words

import (
	"strings"
	"testing"
	"time"

	"core/housekeeping"
	"core/machines"
	"core/number"
	"core/tracker"
)

// Whoever looks at the list sees that an agent waits to be woken, and does not
// take its numbers for those that the item waits for.
func TestListShowsWhatAnAgentWaitsFor(t *testing.T) {
	since := time.Date(time.Now().Year(), 12, 25, 23, 51, 0, 0, time.Local)
	const with = "43 with builder-43 since 25 Dec 23:51"
	for _, c := range []struct {
		name string
		item tracker.Item
		want string
	}{
		{"nothing", tracker.Item{}, with + ": the order"},
		{"the item waits", tracker.Item{After: tracker.After{Numbers: []number.N{41, 42}}}, with + ", after 41 42: the order"},
		{"the agent waits", tracker.Item{Wake: []number.N{57, 58}}, with + ", to be woken after 57 58: the order"},
		{"it came back, and the agent waits", tracker.Item{State: number.State{Why: "41: exit 1\nand more"}, Wake: []number.N{57}},
			with + " (41: exit 1), to be woken after 57: the order"},
		{"until another year", tracker.Item{After: tracker.After{Time: since.AddDate(1, 0, 0)}},
			with + ", after " + since.AddDate(1, 0, 0).Format("2 Jan 2006 15:04") + ": the order"},
	} {
		t.Run(c.name, func(t *testing.T) {
			i := c.item
			i.N, i.With, i.Since, i.Text = 43, "builder-43", since, "the order\nand more"
			if got := listed(nil, housekeeping.Copy{}, []tracker.Item{i}); got != c.want {
				t.Errorf("list says %q, not %q", got, c.want)
			}
		})
	}
}

// Protects: copies that are missing for weeks, and nothing says so. A program that
// reads the list waits for "Nothing is open." alone.
func TestListBeginsWithAMissingCopy(t *testing.T) {
	made := time.Date(time.Now().Year(), 12, 26, 9, 18, 0, 0, time.Local)
	const why = "ssh srv1 sh -s: exit status 1\nWarning: the key is old\nonly 10.4 GB are free on srv1, and 11 are needed.\n"
	without := inFull(housekeeping.Report{}, machines.Free{}, "box")
	for _, c := range []struct {
		name             string
		late, hour       bool
		made             time.Time
		why, list, inUse string
	}{
		{"no failed try", true, true, made, "", "No nightly copy since 26 December, 09:18.\n", "The last good copy is that of 26 December, 09:18"},
		{"refused", true, true, made, why, "No nightly copy since 26 December, 09:18: only 10.4 GB are free on srv1, and 11 are needed.\n",
			"The last good copy is that of 26 December, 09:18\nThe last try to make a copy failed: " + why},
		{"only the day is known", true, false, made, "", "No nightly copy since 26 December.\n", "The last good copy is that of 26 December"},
		{"never", true, false, time.Time{}, "", "There has never been a nightly copy.\n", "There is no good copy"},
		{"refused, and not late", false, true, made, why, "", "The last good copy is that of 26 December, 09:18\nThe last try to make a copy failed: " + why},
	} {
		t.Run(c.name, func(t *testing.T) {
			is := housekeeping.Copy{Wanted: true, Late: c.late, Made: c.made, Hour: c.hour, Why: c.why}
			if got, want := listed(nil, is, nil), c.list+"Nothing is open."; got != want {
				t.Errorf("list says %q, not %q", got, want)
			}
			if got, want := inFull(housekeeping.Report{Copy: is}, machines.Free{}, "box"), without+"\n"+c.inUse; got != want {
				t.Errorf("use says %q, not %q", got, want)
			}
		})
	}
	if !strings.HasSuffix(without, "\nbox") {
		t.Errorf("without a place for copies use says %q", without)
	}
}
