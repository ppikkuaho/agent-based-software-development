//go:build go1.25

package execution

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gui2/internal/merging"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
	"gui2/internal/work/worktest"
)

// A model that a project no longer allows must get nothing more, and no ticket
// may get stuck by that: a start falls back in silence, and of a conversation
// that can have no further turn the coordinator hears, also when it waited for
// an answer. If the model is allowed again, the conversation takes its messages.
// Once the ticket is taken from it or merged, they ask nobody for anything and
// are not tried again. No other test changes the list after the order.
func TestTheListIsAskedAtEachStartAndTurn(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const listed = `[{"Model":"small"}]`
	for name, c := range map[string]struct {
		list  string
		waits bool
		says  string
	}{"gone": {`[]`, true, "The project's list no longer allows small. Give the ticket to another implementer with gui2 plan reassign, or allow the model again"},
		"unknown field": {`[{"Model":"small","Later":true}]`, false,
			"This build does not know Later at small in Models, so it does not allow that model. Give the ticket to another implementer with gui2 plan reassign"},
		"needs the sandbox": {`[{"Model":"small","Sandbox":true}]`, false,
			"The project's list no longer allows small outside the sandbox, where this conversation works. Give the ticket to another implementer with gui2 plan reassign"}} {
		t.Run(name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			t.Setenv("HOME", home)
			p, err := project.Establish(project.Session{Home: home, ID: "manager"}, "test", filepath.Join(home, "project"))
			must(err)
			s, err := work.Open(p)
			must(err)
			defer s.Close()
			worktest.Production(t, p, s, 3)
			for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=f", "-c", "user.email=f@example.invalid", "commit", "-q", "--allow-empty", "-m", "base"}} {
				cmd := exec.Command("git", args...)
				cmd.Dir = p.Workspace
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
			}
			dir, err := p.Operations()
			must(err)
			settings := func(models, own string) string {
				t.Helper()
				data, err := json.Marshal(struct {
					Settings
					Models json.RawMessage
				}{Settings{Home: home, Path: os.Getenv("PATH"), Roles: map[string]RoleSetting{"implementer": {Model: own}}}, json.RawMessage(models)})
				must(err)
				return string(data)
			}
			set := func(models, own string) {
				t.Helper()
				must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings(models, own)), 0600))
			}
			// The stand-in notes its model. In the middle of a first turn it puts the
			// file "next" in the place of the settings.
			own, err := sessions.OwnFolder()
			must(err)
			freehand(t, "")
			must(os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"provider":"claude"}`), 0600))
			dev := filepath.Join(own, "dev")
			t.Cleanup(func() { os.Remove(dev) })
			must(os.WriteFile(dev, []byte("#!/bin/sh\n"), 0700))
			must(os.WriteFile(filepath.Join(own, "gui2-freehand"), []byte(`#!/bin/sh
echo "$2" >> "$HOME/models"
id=${9:-$(basename "$PWD")}
d=$FREEHAND_HOME/sessions/$id
resumed=true
if [ -z "$9" ]; then
  resumed=false
  mkdir -p "$d/.state" "$d/log"
  : > "$d/.state/session.lock"
  : > "$d/log/journal.jsonl"
  echo '{"status":"idle"}' > "$d/.state/meta.json"
  echo '{"id":"'"$id"'","cwd":"'"$PWD"'","interactive":false}' > "$d/session.json"
  echo '{"model":"'"$2"'","reasoning_effort":"'"$4"'","workdir":"'"$PWD"'"}' > "$d/config.json"
  echo '{"items":[{}]}' > "$d/transcript.json"
fi
echo '{"type":"session","id":"'"$id"'","resumed":'$resumed',"path":"'"$d"'"}'
[ ! -f "$HOME/next" ] || mv "$HOME/next" "`+dir+`/settings.json"
echo '{"type":"result","session":"'"$d"'","model":"'"$2"'","status":"done"}'
`), 0700))
			models := func(want ...string) {
				t.Helper()
				data, _ := os.ReadFile(filepath.Join(home, "models"))
				if got := strings.Fields(string(data)); !slices.Equal(got, want) {
					t.Fatalf("turns by %q, want %q", got, want)
				}
			}
			set(listed, "usual")
			order := func(ticket, model string) string {
				t.Helper()
				d, err := s.Detail(project.Session{Home: home, ID: "planner"}, work.TicketDetail{Ticket: ticket, Title: "t", Reason: "r", Goal: "g", Boundaries: "b", Sources: "s", Acceptance: "a", Verification: "v", Model: model})
				must(err)
				return d.Revision
			}
			at, late, plain := order("AT", "small"), order("LATE", "small"), order("PLAIN", "")
			start := func(ticket, revision string) work.Outstanding {
				t.Helper()
				set, err := ReadSettings(p)
				must(err)
				r := Runner{Project: p, Bin: own, Main: merging.Merger{Workspace: p.Workspace, Authority: p.Workspace}, Settings: set}
				run, err := r.Start(ticket, revision, func() (string, error) {
					out, err := exec.Command("git", "-C", p.Workspace, "rev-parse", "HEAD").Output()
					return strings.TrimSpace(string(out)), err
				})
				must(err)
				all, err := s.Unfinished()
				must(err)
				i := slices.IndexFunc(all, func(a work.Outstanding) bool { return a.Attempt == run.Assignment.Attempt })
				return all[i]
			}
			turn := func(a work.Outstanding) {
				t.Helper()
				m, err := s.Send(p.Manager, a.Target.Session.ID, 0, "news")
				must(err)
				if err = Receive(p, a.Target.Session.ID); err == nil || !strings.Contains(err.Error(), "without taking message") {
					t.Fatal(err)
				}
				must(s.Accept(a.Target.Session, []int64{m.ID}))
			}
			told := func() []work.Message {
				t.Helper()
				held, err := s.Pending(p.Manager) // There is no coordinator.
				must(err)
				return held
			}

			usual := start("PLAIN", plain)
			small := start("AT", at)
			turn(small)
			models("usual", "small", "small")

			// The list changes in the middle of the next first turn, and with it the role's setting.
			must(s.End(p.Manager, work.Ended{Ticket: "AT", Reason: "again"}, false))
			at = order("AGAIN", "small")
			must(os.WriteFile(filepath.Join(home, "next"), []byte(settings(c.list, "other")), 0600))
			small = start("AGAIN", at)
			models("usual", "small", "small", "small")
			worker := small.Target.Session
			w := &watcher{Runner: Runner{Project: p}, dir: dir, s: s, running: map[string]bool{}, tried: map[string]bool{}}
			if c.waits {
				question, err := s.Send(worker, "planner", 0, "which?")
				must(err)
				_, err = s.Wait(*small.Target)
				must(err)
				must(w.attendTicket(small))
				_, err = s.Send(project.Session{Home: home, ID: "planner"}, "", question.ID, "this")
				must(err)
			}
			for range 3 {
				must(w.attendTicket(small)) // Without an answer to take, it is the reminder that is refused.
				if err = Receive(p, worker.ID); err == nil || err.Error() != c.says {
					t.Fatal(err)
				}
			}
			must(w.attendTicket(small))
			if got := told(); len(got) != 1 || !strings.Contains(got[0].Text, unreachable("ticket AGAIN (attempt 1)", c.says)) {
				t.Fatalf("the coordinator heard %+v", got)
			}

			// Allowed again, it takes what waited.
			refused := func() {
				t.Helper()
				if err := Receive(p, worker.ID); err == nil || err.Error() != c.says {
					t.Fatal(err)
				}
			}
			set(listed, "other")
			turn(small)
			waited, err := s.Pending(worker)
			must(err)
			for _, m := range waited {
				must(s.Accept(worker, []int64{m.ID}))
			}
			set(c.list, "other")
			older, err := s.Send(p.Manager, worker.ID, 0, "older")
			must(err)
			refused()
			if held, err := s.Wakes(worker); err != nil || len(held) != 1 {
				t.Fatal("its ticket is still its own", held, err)
			}

			// Its ticket is not its own any more.
			if c.waits {
				must(s.End(p.Manager, work.Ended{Ticket: "AGAIN", Reason: "model"}, true))
			} else {
				worktest.Land(t, s, small.Attempt, "main")
			}
			_, err = s.Send(p.Manager, worker.ID, 0, "it is not yours any more")
			must(err)
			refused()
			must(Receive(p, worker.ID)) // Nothing is tried again.
			must(w.attend("turn "+worker.ID, "the work", &worker, "", "", false))
			held, err := s.PendingRecipients()
			must(err)
			untaken, err := s.Untaken()
			must(err)
			if slices.ContainsFunc(held, func(m work.Message) bool { return m.Recipient() == worker }) ||
				slices.ContainsFunc(untaken, func(u work.Untaken) bool { return u.Problem == c.says }) {
				t.Fatalf("still waits: %+v %+v", held, untaken)
			}
			if m, err := s.Read(p.Manager, older.ID); err != nil || m.Accepted != "" || m.Problem == "" {
				t.Fatalf("the record says %+v, %v", m, err)
			}
			set(listed, "other")
			turn(small) // It can still be written to if it can have a turn.
			set(c.list, "other")

			if strings.Contains(c.list, "Sandbox") { // It changes between making the folder and asking for the model.
				set(listed, "other")
				real, err := exec.LookPath("git")
				must(err)
				must(os.WriteFile(filepath.Join(home, "between"), []byte(settings(c.list, "other")), 0600))
				must(os.WriteFile(filepath.Join(home, "git"), []byte("#!/bin/sh\n'"+real+`' "$@" || exit
case "$*" in *"worktree add"*) mv "$HOME/between" "`+dir+`/settings.json";; esac
`), 0700))
				t.Setenv("PATH", home+":"+os.Getenv("PATH"))
			}

			// Neither a start nor the turns of the role's own model depend on the list.
			fallen := start("LATE", late)
			if _, err := os.Stat(filepath.Join(home, "between")); err == nil {
				t.Fatal("the list has not changed in between")
			}
			turn(fallen)
			turn(usual)
			models("usual", "small", "small", "small", "small", "small", "other", "other", "usual")
			if got := told(); len(got) != 1 {
				t.Fatalf("the coordinator heard %+v", got)
			}
		})
	}
}

// The conversation of a listed model keeps its login. If the entry names
// another maker by then, or none, the next turn would go to one that the
// project does not allow any more. The folder is one of a sandbox, as always
// with a maker, so nothing but the maker is a reason here.
func TestAnotherMakerGetsNoTurn(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	p, s, a := working(t, root)
	dir, err := p.Operations()
	must(err)
	freehand(t, "touch \"$FREEHAND_HOME/ran\"\n")
	worker := a.Target.Session
	conversation(t, dir, root, worker.ID, "implementer", lockPath(dir, root))
	must(remember(dir, lockPath(dir, root), "implementer", true, sessions.Headless{Home: root, Directory: root, Model: "m", Effort: "e", Connection: "first"}, worker))
	must(os.WriteFile(root+".closed", []byte("[]"), 0600))
	t.Cleanup(func() { os.Remove(root + ".closed") })
	_, err = s.Send(p.Manager, worker.ID, 0, "news")
	must(err)
	for _, list := range []string{`{"Model":"m","Maker":"second"}`, `{"Model":"m","Sandbox":true}`, ``} {
		must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"Models":[`+list+`]}`), 0600))
		if err = Receive(p, worker.ID); err == nil || err.Error() != "The project's list no longer allows m of first. Give the ticket to another implementer with gui2 plan reassign, or allow the model again" {
			t.Fatal(list, err)
		}
	}
	if _, err = os.Stat(filepath.Join(root, "ran")); !os.IsNotExist(err) {
		t.Fatal("Freehand was started", err)
	}
}
