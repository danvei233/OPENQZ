//go:build !windows && (!linux || (!amd64 && !arm64))

package sandbox

import (
	"context"
	"errors"
	"os"
)

func isLink(s os.FileInfo) bool { return s.Mode()&os.ModeSymlink != 0 }
func startPlatform(context.Context, Config, *os.File, []byte) (*Process, error) {
	return nil, errors.New("unsupported platform for plugin isolation")
}
