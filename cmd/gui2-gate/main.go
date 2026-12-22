// Command gui2-gate is a launcher suite of the existing local landing tool.
// Exit 0/1 is a verified verdict. Other exits are infrastructure failures.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gui2/internal/development"
	"gui2/internal/integration"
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
	// The link identifies the check even when collection failed. It does
	// not prove a verdict. A failure before allocation has no run to link.
	if r.Run != "" {
		err = errors.Join(err, integration.RecordGate(checks.Runs, junit, r.Run))
	} else if err == nil {
		err = errors.New("missing gate run")
	}
	if err != nil {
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
