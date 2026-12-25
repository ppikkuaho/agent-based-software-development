package sessions

import (
	"errors"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gui2/internal/project"
)

var ordinary = "/usr/share/dict/words"

// system is what a program of macOS says about this Mac.
var system = func(program string, args ...string) (string, error) {
	out, err := exec.Command(program, args...).Output()
	return strings.TrimSuffix(string(out), "\n"), err
}

// Names lists what no other maker may get, as a JSON list of it in GUI2_NAMES
// tells Freehand: who wrote the history of this repository, who has an account
// on this Mac, and what this Mac is called. A single word that is also an
// ordinary one is not in it by itself.
func Names(repository string) ([]string, error) {
	list, err := os.ReadFile(ordinary)
	if err != nil {
		return nil, err
	}
	common := map[string]bool{}
	for _, w := range strings.Fields(strings.ToLower(string(list))) {
		common[w] = true
	}
	me, err := user.Current() // from the system: USER is "local" for our agents
	if err != nil {
		return nil, err
	}
	cmd := project.Git("log", "--all", "--format=%an%x00%ae")
	cmd.Dir = repository
	authors, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	people, err := accounts()
	if err != nil {
		return nil, err
	}
	var names []string
	add := func(all ...string) {
		for _, n := range all {
			if utf8.RuneCountInString(n) > 1 && strings.Trim(n, "0123456789") != "" && !common[strings.ToLower(n)] {
				names = append(names, n)
			}
		}
	}
	// Whole: its words, such as Mac and Pro, stand in code.
	for _, which := range []string{"ComputerName", "LocalHostName"} {
		name, err := system("/usr/sbin/scutil", "--get", which)
		if unset := (*exec.ExitError)(nil); err != nil && !errors.As(err, &unset) {
			return nil, err
		} else if err == nil {
			add(name)
		}
	}
	// It can be a third name, from the network, and change with it. After its first dot can be the owner's domain.
	host, err := system("/bin/hostname")
	if err != nil {
		return nil, err
	}
	short, _, _ := strings.Cut(host, ".")
	add(host, short)
	people = append(people, me.Name+"\x00"+me.Username+"\x00"+me.HomeDir)
	for _, person := range people {
		names = append(names, "/Users/"+strings.Split(person, "\x00")[1])
	}
	for _, author := range append(strings.Split(string(authors), "\n"), people...) {
		name, rest, _ := strings.Cut(author, "\x00")
		address, home, account := strings.Cut(rest, "\x00")
		if author == "GUI 2\x00gui2@localhost" || author == "Implementer\x00implementer@localhost" { // both ours
			continue
		}
		add(name, address)
		if account && !strings.HasPrefix(home, "/Users/") || strings.Contains(author, "[bot]") {
			continue // A service or a program, whose words, such as jobs and github, stand in code.
		}
		local, _, _ := strings.Cut(address, "@")
		all := append([]string{local}, strings.Split(local, "+")...) // GitHub's own: NUMBER+ACCOUNT@…
		all = append(all, strings.FieldsFunc(name, func(r rune) bool { return !unicode.In(r, unicode.L, unicode.M, unicode.N) })...)
		add(all...)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// accounts are the full name, the short name and the home of each account on this
// Mac that is a person's or a service's. Any command can see them. Those of macOS itself have other numbers.
func accounts() (people []string, err error) {
	list, err := system("/usr/bin/dscacheutil", "-q", "user")
	if err != nil {
		return nil, err
	}
	for _, entry := range strings.Split(list, "\n\n") {
		has := map[string]string{}
		for _, line := range strings.Split(entry, "\n") {
			field, value, _ := strings.Cut(line, ": ")
			has[field] = strings.TrimSpace(value)
		}
		if id, err := strconv.Atoi(has["uid"]); err == nil && id >= 500 && id <= 59999 && has["name"] != "" {
			people = append(people, has["gecos"]+"\x00"+has["name"]+"\x00"+has["dir"])
		}
	}
	return people, nil
}
