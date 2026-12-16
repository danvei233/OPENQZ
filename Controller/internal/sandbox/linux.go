//go:build linux && (amd64 || arm64)

package sandbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

func isLink(s os.FileInfo) bool { return s.Mode()&os.ModeSymlink != 0 }

func sealed(name string, fill func(*os.File) error) (*os.File, error) {
	fd, e := unix.MemfdCreate(name, unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), name)
	if e = fill(f); e == nil {
		_, e = f.Seek(0, 0)
	}
	if e == nil {
		_, e = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL)
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

// The private net namespace alone does not isolate VM sockets or all other
// socket families. Reject socket creation and alternate io_uring entry points.
// This backend supports only these native 64-bit ABIs, with no x32 fallback.
func networkFilter() ([]byte, error) {
	arch := uint32(unix.AUDIT_ARCH_X86_64)
	if runtime.GOARCH == "arm64" {
		arch = unix.AUDIT_ARCH_AARCH64
	}
	ld := func(offset uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
	}
	eq := func(k uint32, t, f uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: k, Jt: t, Jf: f}
	}
	ret := func(k uint32) unix.SockFilter { return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: k} }
	program := []unix.SockFilter{ld(4), eq(arch, 1, 0), ret(unix.SECCOMP_RET_KILL_PROCESS), ld(0),
		{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: 0x40000000, Jf: 1}, ret(unix.SECCOMP_RET_KILL_PROCESS)}
	for _, nr := range []uint32{unix.SYS_SOCKET, unix.SYS_SOCKETPAIR, unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER, unix.SYS_BPF, unix.SYS_KEYCTL, unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY, unix.SYS_PERF_EVENT_OPEN, unix.SYS_USERFAULTFD} {
		program = append(program, eq(nr, 0, 1), ret(unix.SECCOMP_RET_ERRNO|uint32(unix.EPERM)))
	}
	program = append(program, ret(unix.SECCOMP_RET_ALLOW))
	var buf bytes.Buffer
	err := binary.Write(&buf, binary.NativeEndian, program)
	return buf.Bytes(), err
}

func startPlatform(ctx context.Context, c Config, src *os.File, hash []byte) (*Process, error) {
	const bwrap = "/usr/bin/bwrap"
	bi, e := os.Stat(bwrap)
	if e != nil {
		return nil, fmt.Errorf("sandbox needs %s: %w", bwrap, e)
	}
	if !bi.Mode().IsRegular() || bi.Mode().Perm()&0022 != 0 || bi.Sys().(*syscall.Stat_t).Uid != 0 {
		return nil, errors.New("bubblewrap must be a trusted root-owned executable")
	}
	bin, e := sealed("openice-plugin", func(f *os.File) error { return copyVerified(f, src, hash) })
	if e != nil {
		return nil, e
	}
	defer bin.Close()
	filter, e := networkFilter()
	if e != nil {
		return nil, e
	}
	sf, e := sealed("openice-filter", func(f *os.File) error { _, err := f.Write(filter); return err })
	if e != nil {
		return nil, e
	}
	defer sf.Close()
	// Open the mount root without following links. Refuse any shared data
	// directory: this mount is the one persistent writable surface.
	if e = os.Mkdir(c.DataDir, 0700); e != nil && !os.IsExist(e) {
		return nil, e
	}
	fd, e := unix.Open(c.DataDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	data := os.NewFile(uintptr(fd), c.DataDir)
	defer data.Close()
	st, e := data.Stat()
	if e != nil {
		return nil, e
	}
	if st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("sandbox data must be private (0700) and owned by the host account")
	}
	// The directory descriptor pins the data mount; there is no trusted host traversal
	// of any plugin-created files below it.
	args := []string{"--die-with-parent", "--new-session", "--unshare-all", "--unshare-user", "--unshare-net", "--disable-userns", "--assert-userns-disabled", "--cap-drop", "ALL", "--clearenv",
		"--perms", "0555", "--ro-bind-data", "3", "/plugin", "--bind-fd", "4", "/data", "--dev", "/dev", "--size", "67108864", "--tmpfs", "/tmp",
		"--chdir", "/data", "--setenv", "HOME", "/data", "--setenv", "TMPDIR", "/tmp", "--setenv", "OPENICE_DATA_DIR", "/data", "--setenv", "OPENICE_DB", "/data/main.sqlite", "--setenv", "OPENICE_DB_PATH", "/data/main.sqlite", "--seccomp", "5", "--remount-ro", "/"}
	for k, v := range c.Env {
		args = append(args, "--setenv", k, v)
	}
	args = append(args, "--", "/plugin")
	cmd := exec.Command(bwrap, args...)
	cmd.Dir = filepath.Dir(c.DataDir)
	cmd.Env = []string{}
	cmd.ExtraFiles = []*os.File{bin, data, sf}
	pipes, e := newPipes()
	if e != nil {
		return nil, e
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = pipes.in, pipes.out, pipes.log
	if e = cmd.Start(); e != nil {
		pipes.closeAll()
		return nil, e
	}
	return attach(ctx, c, pipes, func() { cmd.Process.Kill() }, cmd.Wait, func() {}), nil
}
