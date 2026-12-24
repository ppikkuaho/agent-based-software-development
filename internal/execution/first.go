package execution

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gui2/internal/project"
)

// FirstSettings are what production begins with: the paths of the manager's
// own process, and a private repository. Without one named there, it makes it
// beside the project's records. What is wrong in the folder it leaves to the
// manager.
func FirstSettings(p project.Project) (Settings, error) {
	set := Settings{Home: p.Manager.Home, SDK: os.Getenv("GUI2_GO_SDK"), Modules: os.Getenv("GUI2_GO_MODULES"),
		Authority: os.Getenv("GUI2_AUTHORITY"), QueueState: os.Getenv("GUI2_QUEUE_STATE"), Path: os.Getenv("PATH")}
	dir, err := p.Operations()
	if err != nil {
		return set, err
	}
	for _, v := range []string{set.Authority, set.SDK, set.Modules} {
		if v != "" && !filepath.IsAbs(v) || (set.SDK == "") != (set.Modules == "") {
			return set, errors.New("GUI2_AUTHORITY, GUI2_GO_SDK and GUI2_GO_MODULES have to be absolute paths if they are set, and the last two both or neither")
		}
	}
	if set.Authority == "" {
		set.Authority = filepath.Join(dir, "authority.git")
		err = makeAuthority(p.Workspace, set.Authority)
	}
	return set, err
}

// makeAuthority can be repeated until the settings are recorded: before that,
// nothing else has moved main.
func makeAuthority(workspace, authority string) error {
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = workspace
		out, err := cmd.CombinedOutput()
		text := strings.TrimSpace(string(out))
		if err != nil {
			err = fmt.Errorf("git %s: %w: %s", args[0], err, text)
		}
		return text, err
	}
	if inside, err := git("rev-parse", "--show-prefix"); err != nil {
		return fmt.Errorf("%s has no Git repository: %w", workspace, err)
	} else if inside != "" {
		return fmt.Errorf("%s has no Git repository of its own, it is a folder in another one", workspace)
	}
	if _, err := git("rev-parse", "--verify", "-q", "HEAD^{commit}"); err != nil {
		return fmt.Errorf("%s has no commit yet: production begins with the one that is checked out", workspace)
	}
	if branch, _ := git("symbolic-ref", "-q", "HEAD"); branch != "refs/heads/main" {
		return fmt.Errorf("%s has not the branch main checked out, but %q: production begins with main", workspace, strings.TrimPrefix(branch, "refs/heads/"))
	}
	if _, err := git("init", "-q", "--bare", "-b", "main", authority); err != nil {
		return err
	}
	_, err := git("push", "-q", "--no-verify", authority, "+HEAD:refs/heads/main")
	return err
}
