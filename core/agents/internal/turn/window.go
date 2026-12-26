package turn

import "path/filepath"

// wait shows the session $1 of the tmux at $0 once it is there. After about ten
// seconds it tries all the same, and tmux says what is wrong.
const wait = `i=0
until tmux -S "$0" has-session -t "$1" 2>/dev/null || [ $i = 100 ]; do i=$((i+1)); sleep 0.1; done
exec tmux -S "$0" -f /dev/null -u attach-session -t "$1"`

// Window gives two command lines. The first, run in the agent's folder, begins the
// person's window on the conversation, unless it is there. The second shows it in
// the terminal where it runs, and waits for it. The window belongs to a tmux of our
// own, so it goes on when the terminal is closed.
func (t Turns) Window(agent string, role Role, box []string) (begin string, attach []string) {
	socket := filepath.Join(filepath.Dir(t.home), "tmux.sock") // beside core.sock
	env := append([]string{"env", "-u", "TMUX"}, t.env...)     // the person's own tmux is another server
	tmux := quoted(append(env, "tmux", "-S", socket, "-f", "/dev/null", "-u")...)
	window := t.begin(agent, role, box) + ` TERM="$TERM"` + quoted("core-window", role.Model, role.Effort)
	// It looks and types like Freehand alone: no status line, no prefix key taken
	// from it, and the wheel scrolls back.
	begin = tmux + " has-session" + quoted("-t", "="+agent) + " ||" + tmux +
		` start-server \; set -g status off \; set -g prefix None \; set -g mouse on \; set -g history-limit 50000 \;` +
		` set -s escape-time 10 \; new-session -d -c "$PWD"` + quoted("-s", agent, "--", "/bin/sh", "-c", window)
	return begin, append(env, "sh", "-c", wait, socket, "="+agent)
}
