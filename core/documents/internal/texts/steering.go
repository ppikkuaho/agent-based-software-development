package texts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"core/storage"
)

// steering has the texts that are files in the person's own folder of a project.
// The file is the text; the records are its earlier versions.
var steering = map[string]string{
	"charter":      ".gui2/charter.md",
	"current work": ".gui2/current-work.md",
}

// file is where the text lies as a file, "" if only the records have it. The error says
// why the project has no folder now.
func (t Texts) file(project, name string) (string, error) {
	path, is := steering[name]
	if !is {
		return "", nil
	}
	folder, err := t.folder(project)
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, path), nil
}

// readFile gives the text as the records keep it: JSON has no place for a byte that
// is not UTF-8. Otherwise such a file would differ from its record for ever, and
// every look would add a version. False: there is no file.
func readFile(path string) (text string, at time.Time, there bool, err error) {
	info, err := os.Stat(path)
	if err == nil {
		var raw []byte
		raw, err = os.ReadFile(path)
		if err == nil {
			return string([]rune(string(raw))), info.ModTime(), true, nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return "", time.Time{}, false, err
}

func writeFile(path, text string) error {
	// Only .gui2 is made: a project's folder that is gone does not come back empty.
	if err := os.Mkdir(filepath.Dir(path), 0755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return storage.Replace(path, text, 0644)
}
