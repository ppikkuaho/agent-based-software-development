package figures

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	goModule = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)`)
	tests    = regexp.MustCompile(`(^|/)((tests?|trials|testdata|__tests__)/|test[_.][^/]*$)|[._](test|spec)\.\w+$`)
	// What others wrote, hidden files, and documents and data. Every other text
	// counts, so a language that is unknown here is not left out in silence.
	notProgram = regexp.MustCompile(`(^|/)((vendor|node_modules)/|\.)|` +
		`\.(md|rst|adoc|txt|jsonl?|ya?ml|toml|xml|plist|csv|tsv|svg|lock|sum|mod)$`)
)

func init() { add(6, components) }

// components of a Go project are its packages. A file in a folder without Go
// belongs to the package above it. In other projects they are the folders.
func components(f facts) Figure {
	if f.whole != nil {
		return Figure{} // It is a state and not a span.
	}
	r := Figure{Name: "Architecture",
		Definition: "Lines without tests for each component, and which component uses which."}
	files, imports, module := map[string]float64{}, map[string][]string{}, ""
	err := f.main(func(name string, content []byte) {
		if m := goModule.FindSubmatch(content); name == "go.mod" && m != nil {
			module = string(m[1]) + "/"
		}
		program := path.Ext(name) != "" || bytes.HasPrefix(content, []byte("#!"))
		if !program || tests.MatchString(name) || notProgram.MatchString(name) || bytes.IndexByte(content, 0) >= 0 {
			return
		}
		if path.Ext(name) == ".go" {
			var used []string
			// What cannot be parsed still has its lines.
			if parsed, _ := parser.ParseFile(token.NewFileSet(), name, content, parser.ImportsOnly); parsed != nil {
				for _, i := range parsed.Imports {
					used = append(used, strings.Trim(i.Path.Value, "\"`"))
				}
			}
			if slices.Contains(used, "testing") {
				return // It helps tests.
			}
			imports[path.Dir(name)] = append(imports[path.Dir(name)], append(used, "")...) // also without imports
		}
		files[name] = float64(bytes.Count(content, []byte("\n")))
	})
	if err != nil {
		r.Missing = []string{fmt.Sprintf("all of it, because main cannot be read: %v", err)}
		return r
	}
	rows, outside := map[string][]row{}, 0.0
	for name, lines := range files {
		in := path.Dir(name)
		for module != "" && imports[in] == nil && in != "." {
			in = path.Dir(in)
		}
		if module != "" && imports[in] == nil {
			outside += lines
			continue
		}
		rows[in] = append(rows[in], row{value: lines})
	}
	for _, name := range slices.Sorted(maps.Keys(rows)) {
		uses := map[string]bool{}
		for _, i := range imports[name] {
			if used, ours := strings.CutPrefix(i+"/", module); ours && module != "" {
				uses[path.Clean(used)] = true
			}
		}
		r.values = append(r.values, value{name, rows[name], func(rows []row, _ bool) string {
			var lines float64
			for _, r := range rows {
				lines += r.value
			}
			text := fmt.Sprintf("%.0f lines", lines)
			if len(uses) > 0 {
				text += ", uses " + strings.Join(slices.Sorted(maps.Keys(uses)), ", ")
			}
			return text
		}})
	}
	if outside > 0 {
		r.Missing = append(r.Missing, fmt.Sprintf("%.0f lines that are in no Go package or below one", outside))
	}
	if module == "" {
		r.Missing = append(r.Missing, "which folder uses which, because the project is not in Go")
	}
	return r
}
