package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"gui2/internal/project"
)

// A foreground caller cannot answer a question from the very worker
// it is waiting on. Detach the command, not the worker: the ordinary runner
// still owns the ticket lock through every wait and checks Work before spawn.
func dispatch(p project.Project, scope, action string) error {
	dir, err := handoff(p, scope, action, os.Stdin)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct{ Dispatch string }{dir})
}

func handoff(p project.Project, scope, action string, input io.Reader) (string, error) {
	bin, err := os.Executable()
	if err != nil {
		return "", err
	}
	root, err := p.Operations()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, "dispatch-")
	if err != nil {
		return "", err
	}
	result, err := os.Create(filepath.Join(dir, "result.json"))
	if err != nil {
		return "", err
	}
	defer result.Close()
	log, err := os.Create(filepath.Join(dir, "stderr.log"))
	if err != nil {
		return "", err
	}
	defer log.Close()
	read, write, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer read.Close()
	cmd := exec.Command(bin, scope, action, p.Workspace, "--dispatch-child")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, result, log
	cmd.ExtraFiles = []*os.File{write}
	err = cmd.Start()
	write.Close()
	if err != nil {
		return "", err
	}
	// Keep the calling turn active until the independent command has
	// checked the actual caller lock and consumed the request. This does
	// not assert that Work has admitted the operation or started a worker.
	var ready [1]byte
	_, err = io.ReadFull(read, ready[:])
	if err != nil {
		return dir, errors.Join(fmt.Errorf("dispatch not confirmed; inspect %s: %w", dir, err), cmd.Wait())
	}
	if err = cmd.Process.Release(); err != nil {
		return dir, fmt.Errorf("command dispatched; inspect %s: %w", dir, err)
	}
	return dir, nil
}

func dispatchInput(mode string, req any) error {
	if err := input(req); err != nil {
		return err
	}
	if mode == "--dispatch-child" {
		return acknowledgeDispatch()
	}
	return nil
}

// The pipe conveys readiness only. A child invoked directly must pass the
// same locked caller, request and assignment checks as a foreground call.
func acknowledgeDispatch() error {
	const fd = 3 // first ExtraFiles descriptor
	var info syscall.Stat_t
	if err := syscall.Fstat(fd, &info); err != nil || info.Mode&syscall.S_IFMT != syscall.S_IFIFO {
		return errors.New("invalid dispatch pipe")
	}
	defer syscall.Close(fd)
	_, err := syscall.Write(fd, []byte{1})
	return err
}
