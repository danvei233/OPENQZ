package pve

import (
	"os"
	"strconv"
	"syscall"
)

func storageDevice(dir string) string {
	info, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	return strconv.FormatUint(uint64(info.Sys().(*syscall.Stat_t).Dev), 10)
}

func blocks(dir, file string) uint64 {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return 0
	}
	defer root.Close()
	info, e := root.Stat("images/" + file)
	if e != nil || !info.Mode().IsRegular() {
		return 0
	}
	return uint64(info.Sys().(*syscall.Stat_t).Blocks) * 512
}
