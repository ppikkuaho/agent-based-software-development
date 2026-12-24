package sessions

import (
	"os"
	"os/user"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gui2/internal/project"
)

var ordinary = "/usr/share/dict/words"

// Names lists what no other maker may get, as a JSON list of it in GUI2_NAMES
// tells Freehand: who wrote the history of this repository, and who uses this
// Mac. A single word that is also an ordinary one is not in it by itself.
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
	names := []string{"/Users/" + me.Username}
	for _, author := range append(strings.Split(string(authors), "\n"), me.Name+"\x00"+me.Username) {
		name, address, _ := strings.Cut(author, "\x00")
		if author == "GUI 2\x00gui2@localhost" {
			continue
		}
		local, _, _ := strings.Cut(address, "@")
		all := append([]string{name, address, local}, strings.Split(local, "+")...) // GitHub's own: NUMBER+ACCOUNT@…
		all = append(all, strings.FieldsFunc(name, func(r rune) bool { return !unicode.In(r, unicode.L, unicode.M, unicode.N) })...)
		for _, n := range all {
			if utf8.RuneCountInString(n) > 1 && strings.Trim(n, "0123456789") != "" && !common[strings.ToLower(n)] {
				names = append(names, n)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
