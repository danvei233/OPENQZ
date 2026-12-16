package pve

import (
	"os"
	"syscall"
)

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
