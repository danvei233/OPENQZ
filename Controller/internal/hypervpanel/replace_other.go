//go:build !windows

package hypervpanel

import "os"

func replaceSettingsFile(source, destination string) error {
	return os.Rename(source, destination)
}
