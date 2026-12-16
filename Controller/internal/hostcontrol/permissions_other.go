//go:build !windows

package hostcontrol

import (
	"errors"
	"os"
)

func CheckDirectory(path string) error { return checkMode(path, true) }
func CheckFile(path string) error      { return checkMode(path, false) }

func replaceIdentity(src, dest string) error { return os.Rename(src, dest) }

func checkMode(path string, directory bool) error {
	v, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if (directory && !v.IsDir()) || (!directory && !v.Mode().IsRegular()) || v.Mode().Perm()&0077 != 0 {
		return errors.New("controller state must be private and use a regular file or directory")
	}
	return nil
}
