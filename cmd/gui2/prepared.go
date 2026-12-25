package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"gui2/internal/execution"
	"gui2/internal/project"
	"gui2/internal/sessions"
	"gui2/internal/work"
)

const preparedUsage = `gui2 prepared ACTION WORKSPACE (one JSON object on stdin when indicated)
From the manager:
  pause      nothing new starts, is merged or is told; running agents finish their turn and
             take messages in it; a message for anyone else waits for the end of the pause
  resume     continue production, after a pause or when everything has stopped
From anyone:
  inspect    the entry, the assignment in force and its changes, the pause and the places (Slots); the
             first starts of roles (Initial), only if a turn is running or the start is uncertain, with
             neither a session nor a reason for not starting; and each unfinished ticket (Attempts); both
             with session and whether a turn is running (OwnerLive). It changes nothing. The rest of the records:
             plan show and orders, design show and history, architecture show, review show and decisions
  stage      Stage, Revision (show ticket criteria and attempts and any recorded acceptance)
Production starts and merges tickets by itself.
gui2 production --help begins it and sets how many implementers may work.
It uses gui2-freehand and dev beside this executable.`

func input(v any) error {
	text, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	return read(text, v)
}

// read leaves what the input does not name as it is in v.
func read(text []byte, v any) error {
	t := reflect.TypeOf(v).Elem()
	if start := bytes.TrimSpace(text); t.Kind() == reflect.Struct && len(start) > 0 && start[0] != '{' {
		var err error
		if text, err = object(string(text), t); err != nil {
			return err
		}
	}
	d := json.NewDecoder(bytes.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return work.Refusal(v, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}

var emptyEnds = regexp.MustCompile(`\A\s*\z|\A(\s*\n)+|(\n\s*)+\z`)

// object is the JSON of a plain text in which a line "## NAME" begins a field.
func object(text string, t reflect.Type) ([]byte, error) {
	types := map[string]reflect.Type{}
	var names []string
	for _, f := range reflect.VisibleFields(t) {
		if !f.Anonymous {
			types[f.Name], names = f.Type, append(names, f.Name)
		}
	}
	parts := strings.Split("\n"+text, "\n## ")
	if first := strings.TrimSpace(parts[0]); first != "" {
		return nil, fmt.Errorf("%q stands before the first field; begin with a line \"## NAME\", or with { for JSON", first)
	}
	fields := map[string]any{}
	for _, part := range parts[1:] {
		name, value, _ := strings.Cut(part, "\n")
		name, value = strings.TrimSpace(name), emptyEnds.ReplaceAllString(value, "")
		if types[name] == nil {
			return nil, fmt.Errorf("there is no field %q, only %s; a heading inside a text begins with ###", name, strings.Join(names, ", "))
		}
		if _, twice := fields[name]; twice {
			return nil, fmt.Errorf("the field %s is given twice", name)
		}
		switch kind := types[name].Kind(); {
		case kind == reflect.String:
			fields[name] = value
		case kind == reflect.Slice && types[name].Elem().Kind() == reflect.String:
			var texts []*string // null is no text
			if json.Unmarshal([]byte(value), &texts) == nil && texts != nil && !slices.Contains(texts, nil) {
				fields[name] = texts
				break
			}
			list := []string{}
			for _, line := range strings.Split(value, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					list = append(list, line)
				}
			}
			fields[name] = list
		case value == "" && (kind == reflect.Slice || kind == reflect.Pointer):
			fields[name] = nil
		case !json.Valid([]byte(value)):
			return nil, fmt.Errorf("the field %s takes JSON, such as true, 120 or a list in [], not %q", name, value)
		default:
			fields[name] = json.RawMessage(value)
		}
	}
	return json.Marshal(fields)
}

func prepared(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(preparedUsage)
		return nil
	}
	if len(args) != 2 {
		return errors.New(preparedUsage)
	}
	p, err := project.Open(args[1])
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "stage":
		var req struct{ Stage, Revision string }
		if err = input(&req); err != nil {
			return err
		}
		view, err := work.Stage(p, req.Stage, req.Revision)
		if err != nil {
			return err
		}
		return out.Encode(view)
	case "inspect":
		state, err := execution.Inspect(p)
		if err != nil {
			return err
		}
		return out.Encode(state)
	case "pause", "resume":
	default:
		return errors.New(preparedUsage)
	}
	s, err := work.Open(p)
	if err != nil {
		return err
	}
	defer s.Close()
	actor, err := managing(p)
	if err != nil {
		return err
	}
	if args[0] == "pause" {
		return s.Pause(actor, true)
	}
	return execution.Resume(p, s, actor)
}

// managing is the calling conversation if it is the project's manager.
func managing(p project.Project) (project.Session, error) {
	actor, err := sessions.Current()
	if err == nil && actor != p.Manager {
		err = fmt.Errorf("%w: only the project's manager does this", work.ErrAuthority)
	}
	return actor, err
}

func client(p project.Project) (execution.Runner, error) {
	own, err := sessions.OwnFolder()
	if err != nil {
		return execution.Runner{}, err
	}
	set, err := execution.ReadSettings(p)
	if err != nil {
		return execution.Runner{}, err
	}
	m, err := set.Merger(p)
	return execution.Runner{Project: p, Bin: own, Main: m, Settings: set}, err
}
