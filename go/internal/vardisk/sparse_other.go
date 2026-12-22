//go:build !linux

package vardisk

import (
	"errors"
	"os"
)

func clone(_, _ *os.File) error { return errors.ErrUnsupported }

func nextData(_ *os.File, at, _ int64) int64 { return at }
