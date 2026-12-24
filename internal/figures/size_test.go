package figures

import (
	"errors"
	"slices"
	"testing"
)

// Protects: what counts as a component, as its lines and as a use. A mistake
// gives numbers that look plausible, and nothing else computes them.
func TestComponents(t *testing.T) {
	goProject := map[string]string{
		"go.mod":                       "// first\nmodule example.org/x\n\ngo 1.27\n",
		"cmd/x/main.go":                "package main\n\nimport (\n\tb \"example.org/x/internal/b\"\n\t_ \"example.org/xy/a\"\n)\n",
		"internal/a/a.go":              "package a\n",
		"internal/b/b.go":              "package b\nimport \"example.org/x/internal/a\"\n",
		"internal/b/more.go":           "package b\nimport \"fmt\"\nimport \"example.org/x/internal/a\"\n",
		"internal/b/b_test.go":         "package b\nimport \"example.org/x/cmd/x\"\n",
		"internal/b/helper/help.go":    "package helper\nimport \"testing\"\n",
		"internal/b/python/deep/p.py":  "1\n2\n3\n",
		"internal/b/python/test_p.py":  "1\n",
		"internal/b/python/data.json":  "1\n",
		"internal/b/python/picture.py": "\x00\n",
		"internal/b/architecture.md":   "1\n",
		"internal/b/testdata/in.go":    "package in\n",
		"internal/b/LICENSE":           "1\n",
		"internal/b/run":               "#!/bin/sh\n2\n",
		"vendor/other/o.go":            "package other\n",
		"build.sh":                     "1\n2\n",
		"trials/whole.py":              "1\n",
	}
	of := func(files map[string]string) facts {
		return facts{main: func(file func(string, []byte)) error {
			for name, content := range files {
				file(name, []byte(content))
			}
			return nil
		}}
	}
	for _, c := range []struct {
		f             facts
		want, missing []string
	}{
		{of(goProject), []string{
			"cmd/x: 6 lines, uses internal/b (cases: 1)",
			"internal/a: 1 lines (cases: 1)",
			"internal/b: 10 lines, uses internal/a (cases: 4)",
		}, []string{"2 lines that are in no Go package or below one"}},
		{of(map[string]string{"build.sh": "1\n", "src/a.ts": "1\n2\n", "src/b.ts": "1\n", "src/a.test.ts": "1\n", "src/ui/c.ts": "1\n", "README.md": "1\n"}),
			[]string{".: 1 lines (cases: 1)", "src: 3 lines (cases: 2)", "src/ui: 1 lines (cases: 1)"},
			[]string{"which folder uses which, because the project is not in Go"}},
		{facts{main: func(func(string, []byte)) error { return errors.New("gone") }}, nil, []string{"all of it, because main cannot be read: gone"}},
	} {
		r := components(c.f)
		if got := r.Values([]string{"kind"}); !slices.Equal(got, c.want) || !slices.Equal(r.Missing, c.missing) {
			t.Errorf("%q, %q\nwant %q, %q", got, r.Missing, c.want, c.missing)
		}
	}
}
