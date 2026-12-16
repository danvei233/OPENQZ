//go:build windows

package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func isLink(s os.FileInfo) bool {
	a, ok := s.Sys().(*syscall.Win32FileAttributeData)
	return s.Mode()&os.ModeSymlink != 0 || ok && a.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

var deriveSID = windows.NewLazySystemDLL("userenv.dll").NewProc("DeriveAppContainerSidFromAppContainerName")
var createProfile = windows.NewLazySystemDLL("userenv.dll").NewProc("CreateAppContainerProfile")
var getExemptions = windows.NewLazySystemDLL("FirewallAPI.dll").NewProc("NetworkIsolationGetAppContainerConfig")
var kernel = windows.NewLazySystemDLL("kernel32.dll")
var processHeap = kernel.NewProc("GetProcessHeap")
var heapFree = kernel.NewProc("HeapFree")

func containerSID(id, data string) (*windows.SID, error) {
	digest := sha256.Sum256([]byte(id + "\x00" + strings.ToLower(data)))
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf("OPENICE.%x", digest[:16]))
	var sid *windows.SID
	if e := createProfile.Find(); e != nil {
		return nil, e
	}
	r, _, _ := createProfile.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, uintptr(unsafe.Pointer(&sid)))
	if r == 0 {
		return sid, nil
	}
	if uint32(r) != 0x800700b7 {
		return nil, fmt.Errorf("create AppContainer profile: HRESULT %#x", r)
	}
	if e := deriveSID.Find(); e != nil {
		return nil, e
	}
	r, _, _ = deriveSID.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&sid)))
	if r != 0 {
		return nil, fmt.Errorf("derive AppContainer SID: HRESULT %#x", r)
	}
	return sid, nil
}

func checkExemptions(sid *windows.SID) error {
	if e := getExemptions.Find(); e != nil {
		return e
	}
	var n uint32
	var list *windows.SIDAndAttributes
	r, _, _ := getExemptions.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&list)))
	if r != 0 {
		return fmt.Errorf("inspect loopback exemptions: %w", syscall.Errno(r))
	}
	if list != nil {
		// NetworkIsolationGetAppContainerConfig returns separately allocated
		// process-heap SIDs as well as the array itself.
		defer func() {
			heap, _, _ := processHeap.Call()
			for _, entry := range unsafe.Slice(list, n) {
				heapFree.Call(heap, 0, uintptr(unsafe.Pointer(entry.Sid)))
			}
			heapFree.Call(heap, 0, uintptr(unsafe.Pointer(list)))
		}()
	}
	for _, v := range unsafe.Slice(list, n) {
		if sid.Equals(v.Sid) {
			return errors.New("AppContainer has a loopback exemption")
		}
	}
	return nil
}

func descriptor(owner, sid string, writable bool) (*windows.SECURITY_DESCRIPTOR, error) {
	// No shared "all application packages" grant. The package may create
	// children but cannot rename/reparse the mount root or rewrite its ACL.
	s := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + owner + ")"
	if writable {
		s += "(A;;0x1200af;;;" + sid + ")(A;OICIIO;0x1301bf;;;" + sid + ")S:(ML;OICI;NW;;;LW)"
	} else {
		s += "(A;OICI;0x1200a9;;;" + sid + ")"
	}
	return windows.SecurityDescriptorFromString(s)
}

func mkdirACL(path string, sd *windows.SECURITY_DESCRIPTOR) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	return windows.CreateDirectory(p, &sa)
}
func aclBytes(acl *windows.ACL) []byte {
	if acl == nil {
		return nil
	}
	// ACL.AclSize is a uint16 at offset 2 in the Win32 ACL header.
	length := *(*uint16)(unsafe.Add(unsafe.Pointer(acl), 2))
	return unsafe.Slice((*byte)(unsafe.Pointer(acl)), length)
}
func dataDir(path string, expected *windows.SECURITY_DESCRIPTOR) (windows.Handle, error) {
	if e := mkdirACL(path, expected); e != nil && !errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
		return 0, e
	}
	p, _ := windows.UTF16PtrFromString(path)
	// Pin the directory itself and forbid deletion for the entire session.
	h, e := windows.CreateFile(p, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return 0, e
	}
	good := false
	defer func() {
		if !good {
			windows.CloseHandle(h)
		}
	}()
	var info windows.ByHandleFileInformation
	e = windows.GetFileInformationByHandle(h, &info)
	if e != nil {
		return 0, e
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return 0, errors.New("unsafe data root")
	}
	var flags uint32
	e = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0)
	if e != nil {
		return 0, e
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return 0, errors.New("sandbox requires a filesystem with persistent ACLs")
	}
	verify := func() (bool, error) {
		actual, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION)
		if err != nil {
			return false, err
		}
		d, _, err := actual.DACL()
		if err != nil {
			return false, err
		}
		want, _, _ := expected.DACL()
		s, _, err := actual.SACL()
		if err != nil {
			return false, err
		}
		label, _, _ := expected.SACL()
		ctrl, _, err := actual.Control()
		return ctrl&windows.SE_DACL_PROTECTED != 0 && bytes.Equal(aclBytes(d), aclBytes(want)) && bytes.Equal(aclBytes(s), aclBytes(label)), err
	}
	match, e := verify()
	if e != nil {
		return 0, e
	}
	if !match {
		// Only adopt an empty host-created directory. Never apply recursive ACL
		// changes to content supplied by a running or previous plugin.
		entries, err := os.ReadDir(path)
		if err != nil {
			return 0, err
		}
		if len(entries) != 0 {
			return 0, errors.New("existing plugin data has an unexpected ACL")
		}
		d, _, _ := expected.DACL()
		s, _, _ := expected.SACL()
		e = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION, nil, nil, d, s)
		if e != nil {
			return 0, e
		}
		match, e = verify()
		if e != nil {
			return 0, e
		}
		if !match {
			return 0, errors.New("plugin data ACL verification failed")
		}
	}
	good = true
	return h, nil
}

type securityCaps struct {
	sid             *windows.SID
	caps            *windows.SIDAndAttributes
	count, reserved uint32
}

// Windows tags the system Winsock provider catalog with the registryRead
// capability. Go initializes Winsock at net package initialization, even for
// stdio-only gRPC. This SID grants reads on explicitly marked registry keys;
// it is distinct from internetClient and privateNetworkClientServer.
const catalogReadSID = "S-1-15-3-1024-1065365936-1281604716-3511738428-1654721687-432734479-3232135806-4053264122-3456934681"

func tokenCheck(h windows.Handle, want, catalog *windows.SID) error {
	var tok windows.Token
	if e := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); e != nil {
		return e
	}
	defer tok.Close()
	info := func(class uint32) ([]byte, error) {
		var n uint32
		e := windows.GetTokenInformation(tok, class, nil, 0, &n)
		if !errors.Is(e, windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, fmt.Errorf("token info %d: %v", class, e)
		}
		b := make([]byte, n)
		e = windows.GetTokenInformation(tok, class, &b[0], n, &n)
		return b, e
	}
	b, e := info(29)
	if e != nil {
		return e
	}
	if len(b) < 4 || *(*uint32)(unsafe.Pointer(&b[0])) != 1 {
		return errors.New("process lacks AppContainer token")
	}
	b, e = info(31)
	if e != nil {
		return e
	}
	sid := *(**windows.SID)(unsafe.Pointer(&b[0]))
	if sid == nil || !sid.Equals(want) {
		return errors.New("unexpected AppContainer SID")
	}
	b, e = info(30)
	if e != nil {
		return e
	}
	groups := (*windows.Tokengroups)(unsafe.Pointer(&b[0]))
	if groups.GroupCount != 1 || !groups.Groups[0].Sid.Equals(catalog) {
		return errors.New("unexpected AppContainer capabilities")
	}
	return nil
}

func startPlatform(ctx context.Context, c Config, src *os.File, hash []byte) (*Process, error) {
	for _, p := range []string{c.Executable, c.DataDir} {
		v := filepath.VolumeName(p)
		if len(v) != 2 || v[1] != ':' || strings.Contains(p[2:], ":") {
			return nil, errors.New("sandbox requires local drive paths")
		}
		root, _ := windows.UTF16PtrFromString(v + "\\")
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			return nil, errors.New("sandbox requires a fixed local drive")
		}
	}
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return nil, e
	}
	sid, e := containerSID(c.ID, c.DataDir)
	if e != nil {
		return nil, e
	}
	defer windows.FreeSid(sid)
	if e = checkExemptions(sid); e != nil {
		return nil, e
	}
	rw, e := descriptor(user.User.Sid.String(), sid.String(), true)
	if e != nil {
		return nil, e
	}
	ro, e := descriptor(user.User.Sid.String(), sid.String(), false)
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, 16)
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	stage := filepath.Join(filepath.Dir(c.DataDir), fmt.Sprintf(".run-%x", nonce))
	if e = mkdirACL(stage, ro); e != nil {
		return nil, e
	}
	bin := filepath.Join(stage, "plugin.exe")
	cleanupStage := func() { os.Remove(bin); os.Remove(stage) }
	launched := false
	defer func() {
		if !launched {
			cleanupStage()
		}
	}()
	out, e := os.OpenFile(bin, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0500)
	if e != nil {
		return nil, e
	}
	e = copyVerified(out, src, hash)
	ce := out.Close()
	if e != nil {
		return nil, e
	}
	if ce != nil {
		return nil, ce
	}
	dir, e := dataDir(c.DataDir, rw)
	if e != nil {
		return nil, fmt.Errorf("secure data directory: %w", e)
	}
	defer func() {
		if !launched {
			windows.CloseHandle(dir)
		}
	}()
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return nil, e
	}
	defer func() {
		if !launched {
			windows.CloseHandle(job)
		}
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS | windows.JOB_OBJECT_LIMIT_JOB_MEMORY
	limits.BasicLimitInformation.ActiveProcessLimit = 1
	limits.JobMemoryLimit = 512 << 20
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); e != nil {
		return nil, e
	}
	pipes, e := newPipes()
	if e != nil {
		return nil, e
	}
	defer func() {
		if !launched {
			pipes.closeAll()
		}
	}()
	std := []windows.Handle{0, 0, 0}
	for i, f := range []*os.File{pipes.in, pipes.out, pipes.log} {
		e = windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(f.Fd()), windows.CurrentProcess(), &std[i], 0, true, windows.DUPLICATE_SAME_ACCESS)
		if e != nil {
			return nil, e
		}
		defer windows.CloseHandle(std[i])
	}
	attr, e := windows.NewProcThreadAttributeList(4)
	if e != nil {
		return nil, e
	}
	defer attr.Delete()
	catalog, e := windows.StringToSid(catalogReadSID)
	if e != nil {
		return nil, e
	}
	capability := windows.SIDAndAttributes{Sid: catalog, Attributes: windows.SE_GROUP_ENABLED}
	caps := securityCaps{sid: sid, caps: &capability, count: 1}
	var optout uint32 = 1
	for _, a := range []struct {
		id  uintptr
		ptr unsafe.Pointer
		len uintptr
	}{
		{0x20009, unsafe.Pointer(&caps), unsafe.Sizeof(caps)},     // SECURITY_CAPABILITIES
		{0x2000f, unsafe.Pointer(&optout), unsafe.Sizeof(optout)}, // ALL_APPLICATION_PACKAGES_POLICY: LPAC
		{0x2000d, unsafe.Pointer(&job), unsafe.Sizeof(job)},       // JOB_LIST: attached by kernel before first instruction
		{windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&std[0]), uintptr(len(std)) * unsafe.Sizeof(std[0])},
	} {
		if e = attr.Update(a.id, a.ptr, a.len); e != nil {
			return nil, fmt.Errorf("set process attribute %#x: %w", a.id, e)
		}
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attr.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = std[0], std[1], std[2]
	system, e := windows.GetWindowsDirectory()
	if e != nil {
		return nil, e
	}
	db := filepath.Join(c.DataDir, "main.sqlite")
	local, e := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if e != nil {
		return nil, e
	}
	env := []string{"LOCALAPPDATA=" + local, "SystemRoot=" + system, "TMP=" + c.DataDir, "TEMP=" + c.DataDir, "OPENICE_DATA_DIR=" + c.DataDir, "OPENICE_DB=" + db, "OPENICE_DB_PATH=" + db}
	for k, v := range c.Env {
		env = append(env, k+"="+v)
	}
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	path, e := windows.UTF16PtrFromString(bin)
	if e != nil {
		return nil, e
	}
	cmd, _ := windows.UTF16PtrFromString(windows.EscapeArg(bin))
	cwd, _ := windows.UTF16PtrFromString(stage)
	var pi windows.ProcessInformation
	e = windows.CreateProcess(path, cmd, nil, nil, true, windows.CREATE_SUSPENDED|windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_NO_WINDOW, &block[0], cwd, &si.StartupInfo, &pi)
	runtime.KeepAlive(sid)
	runtime.KeepAlive(std)
	if e != nil {
		return nil, fmt.Errorf("start LPAC plugin: %w", e)
	}
	defer windows.CloseHandle(pi.Thread)
	defer func() {
		if !launched {
			windows.TerminateProcess(pi.Process, 1)
			windows.WaitForSingleObject(pi.Process, windows.INFINITE)
			windows.CloseHandle(pi.Process)
		}
	}()
	if e = tokenCheck(pi.Process, sid, catalog); e != nil {
		return nil, e
	}
	if _, e = windows.ResumeThread(pi.Thread); e != nil {
		return nil, e
	}
	launched = true
	return attach(ctx, c, pipes, func() { windows.TerminateJobObject(job, 1) }, func() error {
		_, e := windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		if e != nil {
			return e
		}
		var code uint32
		if e = windows.GetExitCodeProcess(pi.Process, &code); e != nil {
			return e
		}
		if code != 0 {
			return fmt.Errorf("plugin exit code %#x", code)
		}
		return nil
	}, func() {
		windows.CloseHandle(pi.Process)
		windows.CloseHandle(job)
		windows.CloseHandle(dir)
		cleanupStage()
	}), nil
}
