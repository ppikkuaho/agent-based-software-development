//go:build !darwin

package sessions

import "errors"

var errNoSandbox = errors.New("the sandbox needs macOS")

func (Sandbox) Command() ([]string, error) { return nil, errNoSandbox }
func (Sandbox) End() error                 { return errNoSandbox }
