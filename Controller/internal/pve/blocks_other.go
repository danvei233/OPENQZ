//go:build !linux

package pve

func blocks(dir, file string) uint64 { return 0 }
