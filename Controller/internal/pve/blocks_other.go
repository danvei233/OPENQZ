//go:build !linux

package pve

func storageDevice(dir string) string { return "" }

func blocks(dir, file string) uint64 { return 0 }
