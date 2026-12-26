package projects

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// file is the path of projects.json, from which the versions that keep no records of
// projects take what they need: {"REPOSITORY": {"folder": "FOLDER", "orders": 8}}.
type file string

// fields is an entry with all that stands there, each value as it is written, also what
// this version does not know.
type fields map[string]json.RawMessage

// folder is "" if the entry does not say it.
func (e fields) folder() (folder string) {
	json.Unmarshal(e["folder"], &folder)
	return folder
}

// orders is 8 if the entry does not say it, as in the versions that read it.
func (e fields) orders() int {
	n := 8
	if err := json.Unmarshal(e["orders"], &n); err != nil {
		return 8
	}
	return n
}

// set writes both, which any text and number can be.
func (e fields) set(folder string, orders int) {
	e["folder"], _ = json.Marshal(folder)
	e["orders"], _ = json.Marshal(orders)
}

// load gives the entries. A file that is missing has none.
func (f file) load() (map[string]fields, error) {
	text, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]fields{}, nil
	}
	all := map[string]fields{}
	if err == nil {
		err = json.Unmarshal(text, &all)
	}
	if err == nil && all == nil {
		err = errors.New("it says null")
	}
	if err != nil {
		return nil, fmt.Errorf("%s cannot be understood, and nothing was written to it: %w", string(f), err)
	}
	return all, nil
}

// save replaces the file in one step, and the text is on the disk before it: with half a
// file every project would be gone for the versions that read it.
func (f file) save(all map[string]fields) error {
	text, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	coming, err := os.Create(string(f) + ".new")
	if err != nil {
		return err
	}
	_, err = coming.Write(append(text, '\n'))
	if err := errors.Join(err, coming.Sync(), coming.Close()); err != nil {
		return err
	}
	return os.Rename(string(f)+".new", string(f))
}
