package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// mayKnow is the list "Who may call whom" in core/architecture.md. Storage and
// number are the ground that every part stands on.
var mayKnow = map[string][]string{
	"commands":   {"tracker", "agents", "mergequeue", "machines", "documents", "housekeeping", "projects"},
	"tracker":    {"agents", "documents"},
	"agents":     {"machines", "documents", "housekeeping"},
	"mergequeue": {"machines", "housekeeping"},
}

// Whoever uses a door has to import it, so the imports show every call between
// parts. main.go, beside this file, puts the parts together and imports all.
func TestPartsKnowOnlyWhomTheyMay(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, _ fs.DirEntry, err error) error {
		part, _, inPart := strings.Cut(filepath.ToSlash(path), "/")
		if err != nil || !inPart || filepath.Ext(path) != ".go" {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			name, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			inside, ours := strings.CutPrefix(name, "core/")
			known, _, _ := strings.Cut(inside, "/")
			if ours && known != part && known != "storage" && known != "number" && !slices.Contains(mayKnow[part], known) {
				t.Errorf("%s imports %s, and %s may not know %s", path, name, part, known)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
