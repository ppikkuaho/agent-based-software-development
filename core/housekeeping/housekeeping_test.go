package housekeeping_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"core/housekeeping"
	"core/housekeeping/internal/versions"
	"core/storage"
)

// In a pause nothing reaches main, also after the program was started again.
func TestPauseLastsUntilResume(t *testing.T) {
	home := t.TempDir()
	// run is one run of the program, from its start to its end.
	run := func(when string, want bool, do func(d housekeeping.Door, a *storage.Act)) {
		t.Helper()
		s, err := storage.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		d := housekeeping.New(s, func() {})
		s.Act(func(a *storage.Act) error {
			d.Start(a)
			if got := d.Paused(a); got != want {
				t.Errorf("%s: Paused says %v", when, got)
			}
			return nil
		})
		s.Act(func(a *storage.Act) error { do(d, a); return nil })
	}
	run("at first", false, func(d housekeeping.Door, a *storage.Act) { d.Pause(a, "main is being moved") })
	run("after Pause", true, func(d housekeeping.Door, a *storage.Act) { d.Resume(a) })
	run("after Resume", false, func(housekeeping.Door, *storage.Act) {})
}

// A new version comes into use only when the records are safe, stays only when it
// has shown that it runs, and no end of the program on the way loses the exchange.
// The test does with the files what keep.sh does between two programs.
func TestUse(t *testing.T) {
	versions.Trial = time.Second
	home := t.TempDir()
	in := func(name string) string { return filepath.Join(home, "housekeeping", name) }
	read := func(name string) string {
		text, _ := os.ReadFile(in(name))
		return strings.TrimSuffix(string(text), "\n")
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(in(name), []byte(text+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(name string) {
		t.Helper()
		if err := os.RemoveAll(in(name)); err != nil {
			t.Fatal(err)
		}
	}
	copies := func() []string {
		all, _ := filepath.Glob(in("cache/before/*.db"))
		return all
	}
	type exchange struct{ Coming, Folder, Failed, Reason string }
	records := storage.Of[exchange]("housekeeping", "version")
	look := func(s *storage.Store) (e exchange) {
		s.Act(func(a *storage.Act) error { e, _ = records.Get(a, "only"); return nil })
		return e
	}
	until := func(what string, is func() bool) {
		t.Helper()
		for limit := time.Now().Add(20 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(limit) {
				t.Fatalf("not within 20 seconds: %s", what)
			}
		}
	}
	// run is one run of the program: from its start until do is through.
	run := func(do func(s *storage.Store, d housekeeping.Door, ended <-chan struct{})) {
		t.Helper()
		s, err := storage.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		ended := make(chan struct{}, 1)
		d := housekeeping.New(s, func() { ended <- struct{}{} })
		s.Act(func(a *storage.Act) error { d.Start(a); return nil })
		do(s, d, ended)
	}
	use := func(s *storage.Store, d housekeeping.Door, folder string) error {
		return s.Act(func(a *storage.Act) error { return d.Use(a, folder) })
	}
	build := t.TempDir()
	for _, name := range []string{"core", "core-freehand"} {
		if err := os.WriteFile(filepath.Join(build, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}

	// ready waits until the program ends for the new version, and looks at what is there.
	ready := func(s *storage.Store, ended <-chan struct{}, want int) {
		t.Helper()
		select {
		case <-ended:
		case <-time.After(20 * time.Second):
			t.Fatalf("the program does not end for the new version: %+v", look(s))
		}
		next := read("next")
		if e := look(s); e.Coming != build || e.Folder != next {
			t.Fatalf("next is %q, and the record %+v", next, e)
		}
		if _, err := os.Stat(filepath.Join(next, "core")); err != nil {
			t.Error(err)
		}
		all := copies()
		if len(all) != want || filepath.Base(all[len(all)-1]) != filepath.Base(next)+".db" {
			t.Errorf("the copies are %q, wanted %d with that of %s", all, want, next)
		}
	}

	run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) {
		write("current", "the first")
		if use(s, d, t.TempDir()) == nil {
			t.Error("Use takes a folder without a version")
		}
		s.Act(func(a *storage.Act) error { d.Pause(a, "to know the records again"); return nil })
		if err := use(s, d, build); err != nil {
			t.Fatal(err)
		}
		if err := use(s, d, build); err == nil || !strings.Contains(err.Error(), build) {
			t.Errorf("a second Use meanwhile says %v", err)
		}
		ready(s, ended, 1)
	})

	// Broken off before next was there: with the copy of the records, and without
	// it and with half a version.
	remove("next")
	run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) { ready(s, ended, 1) })
	version := read("next")
	remove("next")
	remove("cache/before")
	os.Remove(filepath.Join(version, "core"))
	run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) { ready(s, ended, 1) })

	// The copy, put back, has the records and brings no version.
	back := t.TempDir()
	if err := os.Rename(copies()[0], filepath.Join(back, "records.db")); err != nil {
		t.Fatal(err)
	}
	s, err := storage.Open(back)
	if err != nil {
		t.Fatal(err)
	}
	s.Act(func(a *storage.Act) error {
		if e, _ := records.Get(a, "only"); !housekeeping.New(s, nil).Paused(a) || e != (exchange{}) {
			t.Errorf("the copy has other records, or a version that is coming: %+v", e)
		}
		return nil
	})
	s.Close()

	// The new version runs: on trial first, then for good.
	run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) {
		time.Sleep(versions.Trial / 2)
		if read("current") != "the first" || read("next") != version || use(s, d, build) == nil {
			t.Error("the version stays before its trial is over")
		}
		until("the version is up", func() bool { return look(s) == exchange{} })
		if read("current") != version || read("next") != "" {
			t.Errorf("up, but current is %q and next %q", read("current"), read("next"))
		}
	})

	// Broken off when it was current already: next still there, and next gone. The
	// record is as it was then.
	open := exchange{Coming: build, Folder: version}
	for _, next := range []string{version, ""} {
		if next != "" {
			write("next", next)
		}
		s, err := storage.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		s.Act(func(a *storage.Act) error { records.Put(a, "only", open); return nil })
		s.Close()
		run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) {
			until("the exchange is over", func() bool { return look(s) == exchange{} })
			if read("current") != version || read("next") != "" {
				t.Errorf("current is %q and next %q", read("current"), read("next"))
			}
		})
	}

	// A version that ends on trial: keep.sh writes failed, removes next and starts
	// the one before. Each time the same build, and the reason is that of this time.
	for i := range 6 {
		run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) {
			if err := use(s, d, build); err != nil {
				t.Fatal(err)
			}
			ready(s, ended, min(i+1, 5))
		})
		reason := fmt.Sprintf("panic: no such column\nfor the %d. time", i)
		write("failed", read("next")+"\n"+reason)
		remove("next")
		run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) {
			until("the reason is recorded", func() bool { return look(s) == exchange{Failed: build, Reason: reason} })
		})
	}

	// Without a copy of the records no version comes into use.
	remove("cache/before")
	write("cache/before", "in the way")
	run(func(s *storage.Store, d housekeeping.Door, ended <-chan struct{}) {
		if err := use(s, d, build); err != nil {
			t.Fatal(err)
		}
		until("the failure is recorded", func() bool { return look(s).Coming == "" })
		if e := look(s); e.Failed != build || e.Reason == "" || read("next") != "" || read("current") != version {
			t.Errorf("without a copy: %+v, next %q, current %q", e, read("next"), read("current"))
		}
	})
}
