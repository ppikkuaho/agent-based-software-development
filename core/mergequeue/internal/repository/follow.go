package repository

import "strings"

// Follow brings main in the person's own folder to our main, forward only: with
// the files if main is checked out there, otherwise only the branch. Where that
// would touch the person's own work Git refuses, and everything there stays.
func (r Repository) Follow(folder string) error {
	in := func(args ...string) (string, error) { return git([]string{"-C", folder}, args...) }
	// Without -q, because that also hides why Git refuses to move a branch.
	fetch := func(ref string) error {
		_, err := in("fetch", "--no-tags", "--no-write-fetch-head", r.path, ref)
		return err
	}
	main, err := r.Main()
	if err != nil {
		return err
	}
	// It may take a while. So it comes before the question which branch is checked
	// out, because merge moves whichever it is.
	if err := fetch(mainRef); err != nil {
		return err
	}
	// Without a branch this fails, and then main is not checked out.
	if on, _ := in("symbolic-ref", "-q", "HEAD"); strings.TrimSpace(on) != mainRef {
		return fetch(mainRef + ":" + mainRef)
	}
	// By itself Git overwrites ignored files, and may be set to stash.
	_, err = in("merge", "-q", "--ff-only", "--no-autostash", "--no-overwrite-ignore", main)
	return err
}
