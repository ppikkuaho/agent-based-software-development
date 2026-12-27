package turn

import (
	"os"
	"os/exec"
	"regexp"
	"testing"
)

// Nobody calls core/to-astra.sh until Claude's plan is used up, and then no agent can
// mend it. So its edit of roles.go is tried here with every role: it has to give Astra
// to each one that gets a new agent for each order, and to refuse the others.
func TestToAstraFitsTheRoles(t *testing.T) {
	read := func(path string) string {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	edit := regexp.MustCompile(`(?ms)^to_astra\(\) \{.*?^\}$`).FindString(read("../../../to-astra.sh"))
	astra := regexp.MustCompile(`(?m)^ASTRA, .* = ("[^"]*"),`).FindStringSubmatch(read("freehand/claude.py"))
	if edit == "" || astra == nil {
		t.Fatal("to_astra in to-astra.sh or ASTRA in claude.py is not found")
	}
	read("roles.go") // so that go test does not take an old result for a changed file
	for _, name := range Names {
		edited, err := exec.Command("sh", "-c", edit+"\nto_astra \"$1\" roles.go", "sh", name).Output()
		has := regexp.MustCompile(`"` + name + `": *\{Model: ` + astra[1] + `, `).Match(edited)
		if fits := err == nil && has; fits == One(name) {
			t.Errorf("to-astra.sh gives Astra to %s: %v, but one agent of it lasts: %v", name, fits, One(name))
		}
	}
}
