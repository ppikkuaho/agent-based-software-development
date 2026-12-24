package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"gui2/internal/project"
)

// Door is where dev and gui2 message come out of a place that cannot reach the
// records. The caller gives its words and its standard files, and the same
// command runs here with them, as the conversation that Serve was given.
// Nothing else that the caller says about itself is read.
type Door struct {
	listener *net.UnixListener
	ctx      context.Context
	end      context.CancelFunc
	running  sync.WaitGroup
}

const refusal = "Here only dev and gui2 message work. For anything else ask the planner or the coordinator with gui2 message."

// OpenDoor makes the socket, before the agent starts. Calls wait until Serve.
func OpenDoor(path string) (*Door, error) {
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	d := &Door{listener: l}
	d.ctx, d.end = context.WithCancel(context.Background())
	return d, nil
}

// Serve answers the calls of this conversation until Close, and does not wait.
func (d *Door) Serve(h Headless, ref project.Session) {
	// The last one keeps the command outside from going through a door itself.
	env := slices.Concat(h.Env, []string{"FREEHAND_HOME=" + ref.Home, "FREEHAND_SESSION=" + filepath.Join(ref.Home, "sessions", ref.ID), doorName + "="})
	d.running.Add(1)
	go func() {
		defer d.running.Done()
		defer d.listener.Close() // If it can take no more calls, none may wait for it.
		for {
			c, err := d.listener.AcceptUnix()
			if err != nil {
				return
			}
			d.running.Add(1)
			go func() {
				defer d.running.Done()
				defer c.Close()
				d.answer(c, filepath.Dir(h.Binary), env)
			}()
		}
	}()
}

// Close ends the door and every command that still runs behind it.
func (d *Door) Close() {
	d.end()
	d.listener.Close()
	d.running.Wait()
}

// answer runs one call and tells its status. A text after that is for the caller
// to print: writing to its files here could hold up Close.
func (d *Door) answer(c *net.UnixConn, bin string, env []string) {
	ctx, gone := context.WithCancel(d.ctx)
	defer gone()
	defer context.AfterFunc(ctx, func() { c.Close() })() // also one that never says what it wants
	words, files, err := receive(c)
	for _, f := range files {
		defer f.Close()
	}
	if err != nil || len(files) != 3 || len(words) == 0 {
		return // not from call
	}
	go func() { // The caller says nothing more. When it ends, however it does, this does too.
		_, _ = io.Copy(io.Discard, c)
		gone()
	}()
	if words[0] != "dev" && !(words[0] == "gui2" && len(words) > 1 && words[1] == "message") {
		_, _ = c.Write([]byte("\x01" + refusal))
		return
	}
	cmd := exec.CommandContext(ctx, filepath.Join(bin, words[0]), words[1:]...)
	// Without a ticket dev run takes the checkout it is called in. This process may be
	// in the person's folder, and Git settings in the agent's own can point there.
	cmd.Dir = "/"
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, files[0], files[1], files[2]
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) } // as Freehand ends a command
	if err = cmd.Run(); cmd.ProcessState == nil {
		_, _ = c.Write([]byte("\x01" + err.Error()))
		return
	}
	_, _ = c.Write([]byte{byte(cmd.ProcessState.ExitCode())})
}

// receive takes what call sends.
func receive(c *net.UnixConn) (words []string, files []*os.File, err error) {
	rights := make([]byte, syscall.CmsgSpace(3*4))
	_, n, _, _, err := c.ReadMsgUnix(make([]byte, 1), rights)
	if err != nil {
		return nil, nil, err
	}
	messages, err := syscall.ParseSocketControlMessage(rights[:n])
	for _, m := range messages {
		fds, e := syscall.ParseUnixRights(&m)
		err = errors.Join(err, e)
		for _, fd := range fds {
			files = append(files, os.NewFile(uintptr(fd), "caller"))
		}
	}
	if err == nil {
		err = json.NewDecoder(c).Decode(&words)
	}
	return words, files, err
}

const doorName = "GUI2_DOOR"

// ThroughDoor is the caller's side. If the environment names a door, the command
// runs behind it, and this process ends with its status. Otherwise it does nothing.
func ThroughDoor(program string, args []string) error {
	path := os.Getenv(doorName)
	if path == "" {
		return nil
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	// The files themselves go over, so output, its order and an open input are as without a door.
	if _, _, err = c.WriteMsgUnix([]byte{0}, syscall.UnixRights(0, 1, 2), nil); err != nil {
		return err
	}
	if err = json.NewEncoder(c).Encode(append([]string{program}, args...)); err != nil {
		return err
	}
	outcome, err := io.ReadAll(c)
	if len(outcome) == 0 {
		return errors.Join(errors.New("the command was ended without an outcome"), err)
	}
	if len(outcome) > 1 {
		return errors.New(string(outcome[1:]))
	}
	os.Exit(int(outcome[0]))
	return nil
}
