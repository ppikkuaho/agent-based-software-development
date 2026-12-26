package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// mayKnow is the list "Who may call whom" in core/architecture.md. Every part is
// in it, also one that calls nobody. Storage and number are the ground that every
// part stands on.
var mayKnow = map[string][]string{
	"commands":     {"tracker", "agents", "mergequeue", "machines", "documents", "housekeeping", "projects"},
	"tracker":      {"agents", "documents"},
	"agents":       {"machines", "documents", "housekeeping"},
	"mergequeue":   {"machines", "housekeeping"},
	"machines":     {},
	"projects":     {},
	"documents":    {},
	"housekeeping": {},
	"storage":      {},
	"number":       {},
}

// Whoever uses a door has to import it, so the imports show every call between
// parts. Records and files are asked for by the name of their part, so the names
// show whose they are. main.go, beside this file, puts the parts together and
// imports all; what it hands on is not seen here.
func TestPartsKnowOnlyWhomTheyMay(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, _ fs.DirEntry, err error) error {
		part, _, inPart := strings.Cut(filepath.ToSlash(path), "/")
		if err != nil || !inPart || filepath.Ext(path) != ".go" {
			return err
		}
		if _, listed := mayKnow[part]; !listed {
			t.Errorf("%s belongs to %s, which is not in the list of who may call whom", path, part)
		}
		files := token.NewFileSet()
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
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
		if strings.HasSuffix(path, "_test.go") {
			return nil // tests use names of their own
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !asksStorage(call) {
				return true
			}
			name, ok := call.Args[0].(*ast.BasicLit)
			if part == "commands" || !ok || name.Value != strconv.Quote(part) {
				t.Errorf("%s: %s may ask Storage only for what is its own, with its name written out; the Interface has nothing there",
					files.Position(call.Pos()), part)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// asksStorage says if call is storage.Of or the Folder of the Store. That one has
// one argument; the Folder at the door of Machines has four.
func asksStorage(call *ast.CallExpr) bool {
	called := call.Fun
	if of, ok := called.(*ast.IndexExpr); ok {
		called = of.X // without the type of the records
	}
	name, ok := called.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	from, _ := name.X.(*ast.Ident)
	return name.Sel.Name == "Folder" && len(call.Args) == 1 ||
		name.Sel.Name == "Of" && from != nil && from.Name == "storage"
}
