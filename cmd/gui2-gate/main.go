// Command gui2-gate is a launcher suite of the existing local landing tool.
// Exit 0/1 is a verified verdict. Other exits are infrastructure failures.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"gui2/internal/development"
)

func main() { os.Exit(check()) }
func check() int {
	base, junit := os.Getenv("LANDING_BASE"), os.Getenv("LANDING_JUNIT")
	if len(os.Args) != 4 || base == "" || !filepath.IsAbs(junit) || os.Getenv("LANDING_ROLE") != "train" {
		fmt.Fprintln(os.Stderr, "expected a train candidate, local result path and SDK, modules, runs")
		return 2
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	checks := development.GoCheck{SDK: os.Args[1], Modules: os.Args[2], Runs: os.Args[3]}
	r, err := checks.Run(development.Workspace{Root: root, Base: base})
	json.NewEncoder(os.Stdout).Encode(r)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(junit), "gui2.run"), []byte(r.Run), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	switch r.Outcome {
	case "pass":
		return 0
	case "fail":
		return 1
	}
	return 2
}
