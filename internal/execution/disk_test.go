//go:build go1.25

package execution

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

func TestMain(m *testing.M) { os.Exit(worktest.WithDisk(m.Run)) }

// Each implementer that starts on a short disk fills it further, until the work
// under way fails too. No record changes when there is room again, so a watcher
// that ended or did not ask again would leave the orders for good. And a df that
// fails must not stop production. The orders still count as ready, or a planner
// would be asked for more, and an agent that is there still gets its messages.
// No other test has a short disk.
func TestNobodyNewStartsOnAShortDisk(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const least = LeastFree << 20
	self, err := os.Executable()
	must(err)
	command := filepath.Join(filepath.Dir(self), "gui2") // It notes what is started. A ticket fails, so it is tried once a minute.
	t.Cleanup(func() { os.Remove(command) })
	must(os.WriteFile(command, []byte("#!/bin/sh\necho \"$1\" >> \"$HOME/starts\"\ntest \"$1\" != ticket\n"), 0700))
	for _, c := range []struct {
		name   string
		free   int           // blocks after that time, or -1 if df fails then
		after  time.Duration // before it, one block too few is free
		starts bool
	}{
		{"free again after everybody was told", least, 6*time.Minute + 30*time.Second, true},
		{"always short", least - 1, 0, false},
		{"df fails", -1, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			bin := t.TempDir()
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			must(worktest.Disk(bin, least-1))
			p, s, a, _ := planned(t, root, work.PlannedTicket{Ticket: "V", Stage: "read", Title: "V", Description: "V", Size: "small"})
			must(s.End(p.Manager, work.Ended{Ticket: a.Ticket, Reason: "another one"}, true)) // So it is due again.
			coordinator, planner := project.Session{Home: root, ID: "coordinator"}, project.Session{Home: root, ID: "planner"}
			inv, err := work.Inspect(p)
			must(err)
			// Four orders are as many as have to be ready, and V has none yet.
			must(s.SetAllowance(p.Manager, "four", 4))
			for _, ticket := range []string{"A", "B", "C"} {
				_, err = s.Detail(planner, work.TicketDetail{Ticket: ticket, Title: ticket, Reason: "r", Goal: "g", Boundaries: "b", Sources: "s", Acceptance: "a", Verification: "v"})
				must(err)
			}
			launch, err := s.ReserveInitial(inv.Entry.CoordinatorJob, t.TempDir())
			must(err)
			must(s.AttachInitial(launch, coordinator))
			dir, err := p.Operations()
			must(err)
			repository(t, p.Workspace)
			commits, err := s.Commits()
			must(err)
			log, err := os.Create(filepath.Join(root, "log"))
			must(err)
			defer log.Close()
			old := os.Stderr
			os.Stderr = log
			defer func() { os.Stderr = old }()
			must(os.WriteFile(filepath.Join(root, "planner.lock"), nil, 0600))
			must(remember(dir, filepath.Join(root, "planner.lock"), work.Planner, true, sessions.Headless{Home: root, Directory: root}, planner))
			begun := func(what string) int {
				starts, _ := os.ReadFile(filepath.Join(root, "starts"))
				return strings.Count(string(starts), what+"\n")
			}
			var told []string
			var started time.Duration
			turns := 0 // that began before the planner was sent something
			enough := errors.New("enough")
			synctest.Test(t, func(t *testing.T) { // The clock jumps, as in the tests of the standstill.
				began, changed, sent := time.Now(), false, false
				w := &watcher{Runner: Runner{Project: p, Settings: Settings{Authority: p.Workspace}}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}, ended: make(chan ended, 9)}
				_, err := w.run(func() (int64, error) { // Meanwhile everybody takes what it is told.
					now := time.Since(began)
					if now >= 5*time.Minute && !sent {
						sent = true
						_, err := s.Send(coordinator, planner.ID, 0, "Go on.")
						must(err)
					}
					for _, to := range []project.Session{coordinator, p.Manager, planner, a.Target.Session} {
						held, err := s.Pending(to)
						must(err)
						for _, m := range held {
							if m.Text == "Go on." && begun("session-turn") == turns {
								continue // until it is woken
							}
							what := m.Text
							if strings.Contains(what, "nothing can start by itself") {
								what = "standstill"
							}
							// The fixture's own architecture and plans are for the manager.
							if to != a.Target.Session && !strings.HasPrefix(what, "An architecture was handed in") && !strings.HasPrefix(what, "A plan was recorded") {
								told = append(told, to.ID+": "+what)
							}
							must(s.Accept(to, []int64{m.ID}))
						}
					}
					if !sent {
						turns = begun("session-turn")
					}
					if begun("ticket") > 0 {
						started = now
						return 0, enough
					}
					if now >= c.after && !changed {
						changed = true
						if c.free < 0 {
							must(os.WriteFile(filepath.Join(bin, "df"), []byte("#!/bin/sh\nexit 3\n"), 0700))
						} else {
							must(worktest.Disk(bin, c.free))
						}
					}
					if now >= 10*time.Minute {
						return 0, enough
					}
					return commits()
				})
				if !errors.Is(err, enough) {
					t.Error("the watcher ended after", time.Since(began), err)
				}
				synctest.Wait()
			})
			if got := begun("ticket") > 0; got != c.starts || started > c.after+regular+2*cadence {
				t.Fatal("started:", got, "after", started)
			}
			var want []string // And so nothing about more orders or a number of implementers.
			if c.free >= 0 {
				want = []string{"coordinator: standstill", "manager: standstill", "planner: Go on."}
			}
			if !slices.Equal(told, want) {
				t.Fatalf("told %q, want %q", told, want)
			}
			_, err = log.Seek(0, io.SeekStart)
			must(err)
			said, err := io.ReadAll(log)
			must(err)
			if got := strings.Contains(string(said), "the free disk cannot be told: df: exit status 3"); got != (c.free < 0) {
				t.Fatal(fmt.Sprint("the log has ", string(said)))
			}
		})
	}
}
