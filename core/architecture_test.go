package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	quoted   = regexp.MustCompile("`([^`\n]+)`")
	testName = regexp.MustCompile(`^(Test[A-Z]\w*|test_\w+)$`)
	testMade = regexp.MustCompile(`(?m)^(?:func|\s*(?:async )?def) (Test[A-Z]\w*|test_\w+)\(`)
	endings  = []string{".go", ".py", ".sh", ".md", ".json"}
)

// Each part has its page beside its code, and a page names no test and no file
// that is gone. Whether what it says is true, no program can tell.
func TestPagesNameNothingThatIsGone(t *testing.T) {
	tests := map[string]bool{}
	folders := []string{"."} // of the whole, then of each part
	err := filepath.WalkDir(".", func(path string, _ fs.DirEntry, err error) error {
		folder, name := filepath.Split(path)
		if err != nil || !strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, ".py") {
			return err
		}
		if part := filepath.Clean(folder); name == part+".go" && part != "number" {
			folders = append(folders, part)
		}
		code, err := os.ReadFile(path)
		for _, made := range testMade.FindAllStringSubmatch(string(code), -1) {
			tests[made[1]] = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		page := filepath.Join(folder, "architecture.md")
		text, err := os.ReadFile(page)
		if err != nil {
			t.Error(err)
			continue
		}
		if words := len(strings.Fields(string(text))); folder != "." && words > 600 {
			t.Errorf("%s has %d words, and the page of a part has at most 600", page, words)
		}
		for _, match := range quoted.FindAllStringSubmatch(string(text), -1) {
			name := match[1]
			if testName.MatchString(name) && !tests[name] {
				t.Errorf("%s names the test %s, which is not there", page, name)
			}
			if !strings.Contains(name, "/") && !slices.Contains(endings, filepath.Ext(name)) {
				continue
			}
			inside := strings.TrimPrefix(name, "core/")
			_, inCore := os.Stat(inside)
			_, inPart := os.Stat(filepath.Join(folder, inside))
			if inCore != nil && inPart != nil {
				t.Errorf("%s names %s, which is not there; if this is no file in core, write it without backticks", page, name)
			}
		}
	}
}
