package words

import (
	"testing"
	"time"

	"core/housekeeping"
	"core/number"
	"core/storage"
	"core/tracker"
)

// listed stands in for the Tracker: these items are open.
type listed struct {
	tracker.Door
	items []tracker.Item
}

func (l listed) List(*storage.Act, string) []tracker.Item { return l.items }

// noPause has nothing to say but that there is no pause.
type noPause struct{ housekeeping.Door }

func (noPause) Look(*storage.Act) housekeeping.Report { return housekeeping.Report{} }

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
			got, err := list(nil, Parts{Tracker: listed{items: []tracker.Item{i}}, Housekeeping: noPause{}}, caller{}, nil, "")
			if err != nil || got != c.want {
				t.Errorf("list says %q, %v, not %q", got, err, c.want)
			}
		})
	}
}
