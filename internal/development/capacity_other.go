//go:build !darwin || !cgo

package development

import (
	"errors"
	"runtime"
)

func importantSpace(string) (*int64, error) {
	if runtime.GOOS == "darwin" {
		return nil, errors.New("macOS storage check requires Core Foundation (CGO)")
	}
	return nil, nil
}
