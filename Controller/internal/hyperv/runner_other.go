//go:build !windows

package hyperv

import (
	"errors"
	"os"
)

func ExclusiveRunner(string) (*os.File, error) {
	return nil, errors.New("the Hyper-V persistent runner requires Windows")
}
