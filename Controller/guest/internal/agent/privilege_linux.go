package agent

import (
	"bufio"
	"errors"
	"os"
	"strings"
)

func servicePrivilege() (string, error) {
	if os.Geteuid() != 0 {
		return "", errors.New("start GuestAgent with the root service account")
	}
	return "root", nil
}

func systemVersion() (distribution, version string) {
	f, err := os.Open("/etc/os-release")
	if errors.Is(err, os.ErrNotExist) {
		f, err = os.Open("/usr/lib/os-release")
	}
	if err != nil {
		return "", ""
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		key, value, _ := strings.Cut(lines.Text(), "=")
		switch key {
		case "ID":
			distribution = strings.Trim(value, `"'`)
		case "VERSION_ID":
			version = strings.Trim(value, `"'`)
		}
	}
	return distribution, version
}
