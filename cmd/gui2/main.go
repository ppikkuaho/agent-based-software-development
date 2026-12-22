package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"gui2/internal/project"
	"gui2/internal/sessions"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gui2:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: gui2 establish|open WORKSPACE")
	}
	var p project.Project
	var err error
	switch args[0] {
	case "establish":
		current, e := sessions.Current()
		if e != nil {
			return e
		}
		p, err = project.Establish(current, "", args[1])
	case "open":
		p, err = project.Open(args[1])
	default:
		return errors.New("expected establish or open")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(p)
}
