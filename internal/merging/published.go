package merging

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"gui2/internal/work"
)

// Base is the tip of main, made available in the project's folder without
// moving anything there.
func (m Merger) Base() (string, error) {
	tip, err := m.git("rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return "", err
	}
	return tip, m.fetch(tip)
}

// Files reads each file of the newest main from the repository and leaves
// nothing anywhere. It needs only Authority.
func (m Merger) Files(file func(name string, content []byte)) error {
	// The attributes of a worktree, which a bare repository lacks: export-ignore would leave files out.
	out, err := m.git("--git-dir", m.Authority, "archive", "--worktree-attributes", "--format=tar", "refs/heads/main")
	if err != nil {
		return err
	}
	for files := tar.NewReader(strings.NewReader(out)); ; {
		h, err := files.Next()
		if err == io.EOF {
			return nil
		}
		var content []byte
		if err == nil {
			content, err = io.ReadAll(files)
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			file(h.Name, content)
		}
	}
}

func (m Merger) fetch(commit string) error {
	cmd := m.command("git", "fetch", "-q", "--no-tags", "--no-write-fetch-head", m.Authority, commit)
	cmd.Dir = m.Workspace
	_, err := run(cmd)
	return err
}

// MainlineAt is the published history up to that version. A commit of a side
// branch is refused: nobody ever got that version.
func (m Merger) MainlineAt(version string) ([]string, error) {
	history, err := m.git("rev-list", "--first-parent", "refs/heads/main")
	if err != nil {
		return nil, err
	}
	mainline := strings.Fields(history)
	at := slices.Index(mainline, version)
	if at < 0 {
		return nil, errors.New("assessment must name a published mainline commit")
	}
	return mainline[at:], nil
}

// Published is MainlineAt, and makes that version available in the project's
// folder.
func (m Merger) Published(version string) ([]string, error) {
	mainline, err := m.MainlineAt(version)
	if err != nil {
		return nil, err
	}
	return mainline, m.fetch(version)
}

// Changed names each file that a version of main changed, with the lines that
// came and that went, together. A file that only moved has 0, and so has one that
// is not text. It needs only Authority.
func (m Merger) Changed(version string, file func(name string, lines int)) error {
	out, err := m.git("diff", "--numstat", "-z", "-M", version+"^1", version)
	if err != nil {
		return err
	}
	for parts := strings.Split(out, "\x00"); len(parts) > 1; parts = parts[1:] {
		var added, removed int
		_, _ = fmt.Sscan(parts[0], &added, &removed) // "-" if it is not text
		name := strings.SplitN(parts[0], "\t", 3)[2]
		if name == "" { // It moved: the old name and the new one follow.
			name, parts = parts[2], parts[2:]
		}
		file(name, added+removed)
	}
	return nil
}

// MergeCheck is how a version of main was checked before it was published. Run
// is the folder with the output. A check that had passed for the same files
// before was not run again and has none there.
type MergeCheck struct {
	Run     string `json:",omitempty"`
	Outcome string // pass or missing
	Reason  string `json:",omitempty"` // why it is missing, if known
}

// MergeCheck is a fact for a reviewer. A version that did not get to main
// through Run has none, and no other version's check stands in for it.
func (m Merger) MergeCheck(s *work.Store, version string) MergeCheck {
	id, err := s.MergedAs(version)
	switch {
	case err != nil:
		return MergeCheck{Outcome: "missing", Reason: err.Error()}
	case id == 0:
		return MergeCheck{Outcome: "missing"}
	}
	return MergeCheck{Run: m.output(id), Outcome: "pass"}
}
