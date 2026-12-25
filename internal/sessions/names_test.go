package sessions

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A name that is missing here goes to another maker, and nothing shows it. Our
// agents start with USER=local, and USER must not pass for the account. A worker
// of the pool can have an account of that name, so the test takes another.
func TestNamesHasEveryAuthorAndTheAccount(t *testing.T) {
	t.Setenv("USER", "nobody-here")
	t.Setenv("LOGNAME", "nobody-here")
	id, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatal(err)
	}
	defer func(old string) { ordinary = old }(ordinary)
	ordinary = filepath.Join(t.TempDir(), "words")
	if err = os.WriteFile(ordinary, []byte("Mark\nwill\nliisa\n"), 0600); err != nil {
		t.Fatal(err)
	}
	defer func(old func(string, ...string) (string, error)) { system = old }(system)
	called := map[string]string{"ComputerName": "Rose's MacBook Pro", "LocalHostName": "Roses-MacBook-Pro"}
	host, hostErr := "rose-laptop.virtanen.example", error(nil)
	system = func(program string, args ...string) (string, error) {
		if program == "/bin/hostname" {
			return host, hostErr
		}
		if args[0] == "-q" {
			return "name: _www\nuid: 70\ngecos: World Wide Web Server\n\nname: anna\npassword: ********\nuid: 502\ngid: 20\ndir: /Users/anna\ngecos: Anna Virtanen\n\nname: webpool\nuid: 650\ndir: /var/webpool\ngecos: Webbot pool jobs\n\nname: nobody\nuid: -2\ngecos: Unprivileged User\n", nil
		}
		if name := called[args[1]]; name != "" {
			return name, nil
		}
		return "", &exec.ExitError{} // It is not set.
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	git("init", "-q")
	for _, author := range []string{"GUI 2 <gui2@localhost>", "Mark J. Will <will@example.org>", "Anna-Liisa Mäki <12+alm@users.noreply.github.com>", "Implementer <implementer@localhost>",
		"github-actions[bot] <41+github-actions[bot]@users.noreply.github.com>", "Renovate <renovate[bot]@example.org>"} {
		git("-c", "user.name=GUI 2", "-c", "user.email=gui2@localhost", "commit", "-q", "--allow-empty", "-m", "x", "--author", author)
	}
	names, err := Names(dir)
	if err != nil {
		t.Fatal(err)
	}
	account := strings.TrimSpace(string(id))
	for _, want := range []string{account, "/Users/" + account, "Mark J. Will", "will@example.org",
		"Anna-Liisa Mäki", "Anna", "Mäki", "12+alm@users.noreply.github.com", "12+alm", "alm",
		"Rose's MacBook Pro", "Roses-MacBook-Pro", "rose-laptop.virtanen.example", "rose-laptop", "anna", "/Users/anna", "Anna Virtanen", "Virtanen",
		"webpool", "Webbot pool jobs", "github-actions[bot]", "41+github-actions[bot]@users.noreply.github.com", "renovate[bot]@example.org"} {
		if !slices.Contains(names, want) {
			t.Errorf("%q is missing in %q", want, names)
		}
	}
	for _, not := range []string{"Mark", "Will", "will", "Liisa", "J", "12", "2", "GUI", "GUI 2", "gui2", "nobody-here", "/Users/nobody-here", "Implementer", "implementer",
		"MacBook", "Pro", "Rose", "Roses", "_www", "World Wide Web Server", "nobody",
		"Webbot", "pool", "jobs", "github", "actions", "bot", "renovate"} {
		if slices.Contains(names, not) {
			t.Errorf("%q is in %q", not, names)
		}
	}
	called = map[string]string{"ComputerName": "Will"} // one ordinary word, and one that is not set
	if names, err = Names(dir); err != nil || slices.Contains(names, "Will") || slices.Contains(names, "") {
		t.Fatal(names, err)
	}
	for _, c := range []struct {
		host string
		want []string // of these: what hostname prints, and the part before its first dot
	}{{"rose-laptop", []string{"rose-laptop"}}, {"Will", nil}, {"will.example.net", []string{"will.example.net"}}, {"Roses-Mac", []string{"Roses-Mac"}}} {
		host, called = c.host, map[string]string{"LocalHostName": "Roses-Mac"}
		names, err = Names(dir)
		short, _, _ := strings.Cut(host, ".")
		got := slices.DeleteFunc(names, func(n string) bool { return n != host && n != short })
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("hostname %q: %q, %v", host, got, err)
		}
	}
	host, hostErr = "", &exec.ExitError{}
	if _, err = Names(dir); !errors.Is(err, hostErr) {
		t.Errorf("hostname cannot be asked: %v", err)
	}
}
