//go:build ignore

// The program of sandbox.py and compare.py, which build and start it: nobody else does. It reads a sessions.Sandbox and
// prints what Command says, or with "end" as its argument calls End. It needs macOS and Go, and no time worth naming.
package main

import (
	"encoding/json"
	"log"
	"os"

	"gui2/internal/sessions"
)

func main() {
	var s sessions.Sandbox
	err := json.NewDecoder(os.Stdin).Decode(&s)
	var words []string
	if err == nil && len(os.Args) > 1 {
		err = s.End()
	} else if err == nil {
		words, err = s.Command()
	}
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(words); err != nil {
		log.Fatal(err)
	}
}
