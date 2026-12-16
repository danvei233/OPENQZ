package operations

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	guestv1 "openqz/guest-protocol/v1"
)

const (
	fileLimit = 256 << 20
	fileSlots = 32
	fileIdle  = 15 * time.Minute
	stageTag  = ".openqz-stage-"
)

// Files owns the configured workspace and temporary uploads across control reconnects.
type Files struct {
	mu        sync.Mutex
	root      *os.Root
	next      uint32
	uploads   map[string]*transfer
	downloads map[uint32]*transfer
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

type transfer struct {
	token, owner, path, stage string
	id                        uint32
	offset, total             uint64
	digest                    []byte
	hash                      hash.Hash
	file                      *os.File
	info                      os.FileInfo
	published                 bool
	touched                   time.Time
	downloadSession           string
}

func OpenFiles(directory string) (*Files, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	f := &Files{
		root: root, uploads: make(map[string]*transfer), downloads: make(map[uint32]*transfer),
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	go f.reap()
	return f, nil
}

func (f *Files) Close() {
	f.closeOnce.Do(func() {
		close(f.stop)
		<-f.done
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, t := range f.uploads {
			f.dispose(t)
		}
		for _, t := range f.downloads {
			f.dispose(t)
		}
		_ = f.root.Close()
	})
}

func (f *Files) reap() {
	defer close(f.done)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-f.stop:
			return
		case <-ticker.C:
			f.mu.Lock()
			f.prune()
			f.mu.Unlock()
		}
	}
}

// closeDownloads releases read descriptors owned by an ended native session.
// Uploads stay in the workspace until resumed, published or collected.
func (f *Files) closeDownloads(session string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, t := range f.downloads {
		if t.downloadSession == session {
			f.dispose(t)
			delete(f.downloads, id)
		}
	}
}

func (f *Files) dispose(t *transfer) {
	if t.file != nil {
		_ = t.file.Close()
		t.file = nil
	}
	if t.stage != "" && !t.published {
		_ = f.root.Remove(t.stage)
	}
}

func (f *Files) prune() {
	now := time.Now()
	for token, t := range f.uploads {
		if now.Sub(t.touched) > fileIdle {
			f.dispose(t)
			delete(f.uploads, token)
		}
	}
	for id, t := range f.downloads {
		if now.Sub(t.touched) > fileIdle {
			f.dispose(t)
			delete(f.downloads, id)
		}
	}
}

func (f *Files) nextID() (uint32, error) {
	if f.next == (1<<31)-1 {
		return 0, errors.New("guest file stream IDs exhausted")
	}
	f.next++
	return f.next | 1<<31, nil
}

func safePath(name string, rootOK bool) (string, error) {
	if len(name) > 1024 || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") || (name == "." && !rootOK) {
		return "", errors.New("expected a workspace-relative path")
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(strings.ToLower(part), stageTag) || (runtime.GOOS == "windows" && part != "." && strings.TrimRight(part, ". ") != part) {
			return "", errors.New("reserved workspace path")
		}
	}
	return name, nil
}

func (f *Files) handle(owner, session string, req *guestv1.FileRequest) (response *guestv1.Response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prune()
	var err error
	switch op := req.GetOperation().(type) {
	case *guestv1.FileRequest_Upload:
		response, err = f.openUpload(owner, op.Upload)
	case *guestv1.FileRequest_UploadStatus:
		var t *transfer
		t, err = f.upload(owner, op.UploadStatus)
		if err == nil {
			response = t.result()
		}
	case *guestv1.FileRequest_CommitUpload:
		response, err = f.commit(owner, op.CommitUpload.GetResumeToken())
	case *guestv1.FileRequest_Download:
		response, err = f.openDownload(owner, session, op.Download)
	case *guestv1.FileRequest_Read:
		response, err = f.readDownload(owner, session, op.Read)
	case *guestv1.FileRequest_CloseDownload:
		t := f.downloads[op.CloseDownload]
		if t == nil || t.owner != owner || t.downloadSession != session {
			err = fs.ErrNotExist
		} else {
			f.dispose(t)
			delete(f.downloads, t.id)
			response = ok()
		}
	case *guestv1.FileRequest_List:
		response, err = f.list(op.List)
	case *guestv1.FileRequest_Stat:
		var name string
		if name, err = safePath(op.Stat, true); err == nil {
			var stat fs.FileInfo
			stat, err = f.root.Lstat(name)
			if err == nil {
				response = &guestv1.Response{Result: &guestv1.Response_File{File: fileInfo(name, stat)}}
			}
		}
	case *guestv1.FileRequest_Checksum:
		var file *os.File
		var digest []byte
		file, digest, err = f.digest(op.Checksum)
		if err == nil {
			_ = file.Close()
			response = &guestv1.Response{Result: &guestv1.Response_Sha256{Sha256: digest}}
		}
	case *guestv1.FileRequest_Mkdir:
		var name string
		if name, err = safePath(op.Mkdir, false); err == nil {
			err = f.root.Mkdir(name, 0700)
		}
	case *guestv1.FileRequest_Remove:
		var name string
		if name, err = safePath(op.Remove, false); err == nil {
			err = f.root.Remove(name)
		}
	case *guestv1.FileRequest_Rename:
		var src, dst string
		if src, err = safePath(op.Rename.GetSource(), false); err == nil {
			if dst, err = safePath(op.Rename.GetDestination(), false); err == nil {
				err = f.root.Rename(src, dst)
			}
		}
	case *guestv1.FileRequest_Chmod:
		if runtime.GOOS == "windows" {
			return fail("unsupported", errors.New("POSIX chmod is unavailable on Windows"))
		}
		var name string
		if name, err = safePath(op.Chmod.GetPath(), false); err == nil {
			if op.Chmod.GetPosixMode()&^0777 != 0 {
				err = errors.New("expected POSIX permission bits between 0000 and 0777")
			} else {
				var file *os.File
				file, err = openRegular(f.root, name)
				if err == nil {
					err = file.Chmod(fs.FileMode(op.Chmod.GetPosixMode()))
					_ = file.Close()
				}
			}
		}
	default:
		err = errors.New("missing file operation")
	}
	if err != nil {
		return fileFailure(err)
	}
	if response == nil {
		return ok()
	}
	return response
}

func fileFailure(err error) *guestv1.Response {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fail("not_found", err)
	case errors.Is(err, fs.ErrPermission):
		return fail("permission_denied", err)
	default:
		return fail("file_failed", err)
	}
}

func (t *transfer) result() *guestv1.Response {
	return &guestv1.Response{Result: &guestv1.Response_Transfer{Transfer: &guestv1.TransferState{
		StreamId: t.id, ResumeToken: []byte(t.token), CommittedOffset: t.offset, TotalSize: &t.total,
		Sha256: t.digest, Published: t.published,
	}}}
}

func (f *Files) upload(owner string, token []byte) (*transfer, error) {
	t := f.uploads[string(token)]
	if t == nil || t.owner != owner {
		return nil, fs.ErrNotExist
	}
	t.touched = time.Now()
	return t, nil
}

func (f *Files) openUpload(owner string, req *guestv1.Transfer) (*guestv1.Response, error) {
	name, err := safePath(req.GetPath(), false)
	if err != nil {
		return nil, err
	}
	if req == nil || req.TotalSize == nil || req.GetTotalSize() > fileLimit || len(req.GetSha256()) != sha256.Size {
		return nil, errors.New("upload requires total size up to 256 MiB and SHA-256")
	}
	if len(req.GetResumeToken()) > 0 {
		t, err := f.upload(owner, req.GetResumeToken())
		if err != nil {
			return nil, err
		}
		if t.path != name || t.total != req.GetTotalSize() || !bytes.Equal(t.digest, req.GetSha256()) || t.offset != req.GetOffset() {
			return nil, errors.New("upload resume metadata or offset changed")
		}
		return t.result(), nil
	}
	if len(f.uploads) >= fileSlots || req.GetOffset() != 0 {
		return nil, errors.New("upload limit reached or initial offset is nonzero")
	}
	id, err := f.nextID()
	if err != nil {
		return nil, err
	}
	var raw [24]byte
	_, _ = rand.Read(raw[:])
	token := hex.EncodeToString(raw[:])
	stage := path.Join(path.Dir(name), stageTag+token)
	file, err := f.root.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	t := &transfer{token: token, owner: owner, path: name, stage: stage, id: id, total: req.GetTotalSize(),
		digest: bytes.Clone(req.GetSha256()), hash: sha256.New(), file: file, touched: time.Now()}
	f.uploads[token] = t
	return t.result(), nil
}

func (f *Files) input(owner string, data *guestv1.StreamData) *guestv1.Response {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prune()
	for _, t := range f.uploads {
		if t.id != data.GetStreamId() || t.owner != owner {
			continue
		}
		chunk := data.GetData()
		if t.file == nil || data.GetOffset() != t.offset || len(chunk) == 0 ||
			len(chunk) > ChunkBytes || uint64(len(chunk)) > t.total-t.offset {
			return fail("invalid_input", errors.New("invalid upload offset, completion or chunk length"))
		}
		n, err := t.file.Write(chunk)
		if n > 0 {
			_, _ = t.hash.Write(chunk[:n])
			t.offset += uint64(n)
		}
		if err == nil && n != len(chunk) {
			err = io.ErrShortWrite
		}
		t.touched = time.Now()
		if err != nil {
			return fileFailure(err)
		}
		return t.result()
	}
	return fileFailure(fs.ErrNotExist)
}

func (f *Files) commit(owner string, token []byte) (*guestv1.Response, error) {
	t, err := f.upload(owner, token)
	if err != nil {
		return nil, err
	}
	if t.published {
		return t.result(), nil
	}
	if t.offset != t.total || !bytes.Equal(t.hash.Sum(nil), t.digest) {
		return nil, errors.New("upload size or SHA-256 mismatch")
	}
	if t.file != nil {
		if err := t.file.Sync(); err != nil {
			return nil, err
		}
		err := t.file.Close()
		t.file = nil
		if err != nil {
			f.dispose(t)
			delete(f.uploads, t.token)
			return nil, err
		}
	}
	if err := f.root.Rename(t.stage, t.path); err != nil {
		return nil, err
	}
	t.published = true
	return t.result(), nil
}

func (f *Files) digest(name string) (*os.File, []byte, error) {
	name, err := safePath(name, false)
	if err != nil {
		return nil, nil, err
	}
	stat, err := f.root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > fileLimit {
		return nil, nil, errors.New("expected a regular file up to 256 MiB")
	}
	file, err := openRegular(f.root, name)
	if err != nil {
		return nil, nil, err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(file, fileLimit+1))
	post, statErr := file.Stat()
	if err != nil || statErr != nil || n != stat.Size() || !sameFile(stat, post) {
		_ = file.Close()
		return nil, nil, errors.Join(errors.New("file changed during checksum"), err, statErr)
	}
	return file, h.Sum(nil), nil
}

func sameFile(a, b fs.FileInfo) bool {
	return a != nil && b != nil && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (f *Files) openDownload(owner, session string, req *guestv1.Transfer) (*guestv1.Response, error) {
	if len(f.downloads) >= fileSlots {
		return nil, errors.New("too many active downloads")
	}
	file, digest, err := f.digest(req.GetPath())
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = file.Close()
		}
	}()
	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}
	total := uint64(stat.Size())
	if req.GetOffset() > total || (req.GetOffset() != 0 && len(req.GetSha256()) == 0) ||
		(len(req.GetSha256()) > 0 && !bytes.Equal(req.GetSha256(), digest)) {
		return nil, errors.New("download offset or SHA-256 conflicts with current file")
	}
	id, err := f.nextID()
	if err != nil {
		return nil, err
	}
	t := &transfer{owner: owner, path: req.GetPath(), file: file, id: id, offset: req.GetOffset(),
		total: total, digest: digest, touched: time.Now(), info: stat, downloadSession: session}
	f.downloads[id] = t
	keep = true
	return t.result(), nil
}

func (f *Files) readDownload(owner, session string, req *guestv1.FileRead) (*guestv1.Response, error) {
	t := f.downloads[req.GetStreamId()]
	if t == nil || t.owner != owner || t.downloadSession != session {
		return nil, fs.ErrNotExist
	}
	if req.GetOffset() != t.offset {
		return nil, fmt.Errorf("download offset must equal %d", t.offset)
	}
	info, err := t.file.Stat()
	if err != nil {
		return nil, err
	}
	if !sameFile(t.info, info) {
		return nil, errors.New("download source changed")
	}
	body := make([]byte, min(ChunkBytes, t.total-t.offset))
	if len(body) > 0 {
		if _, err := t.file.ReadAt(body, int64(t.offset)); err != nil {
			return nil, err
		}
	}
	chunk := &guestv1.StreamData{StreamId: t.id, Kind: guestv1.StreamData_KIND_FILE, Offset: t.offset, Data: body}
	t.offset += uint64(len(body))
	t.touched = time.Now()
	chunk.EndOfStream = t.offset == t.total
	return &guestv1.Response{Result: &guestv1.Response_Data{Data: chunk}}, nil
}

func fileInfo(name string, info fs.FileInfo) *guestv1.FileInfo {
	kind := "other"
	switch {
	case info.IsDir():
		kind = "directory"
	case info.Mode().IsRegular():
		kind = "file"
	case info.Mode()&os.ModeSymlink != 0:
		kind = "symlink"
	}
	return &guestv1.FileInfo{Path: name, Kind: kind, Size: uint64(max(0, info.Size())), ModifiedUnixMillis: uint64(max(0, info.ModTime().UnixMilli()))}
}

func (f *Files) list(req *guestv1.DirectoryPage) (*guestv1.Response, error) {
	dir, err := safePath(req.GetPath(), true)
	if err != nil {
		return nil, err
	}
	page := req.GetPage()
	cursor := string(page.GetCursor())
	if len(cursor) > 1024 || page.GetLimit() > 64 {
		return nil, errors.New("invalid file page")
	}
	limit := int(page.GetLimit())
	if limit == 0 {
		limit = 20
	}
	out := &guestv1.FilePage{}
	directory, err := openDirectory(f.root, dir)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	// Maintain just the smallest limit+1 names instead of allocating the directory.
	names := make([]string, 0, limit+1)
	scanned := 0
	for {
		items, err := directory.Readdirnames(128)
		scanned += len(items)
		if scanned > 50000 {
			return nil, errors.New("directory has more than 50,000 entries")
		}
		for _, name := range items {
			if name <= cursor || strings.HasPrefix(strings.ToLower(name), stageTag) {
				continue
			}
			j := 0
			for j < len(names) && names[j] < name {
				j++
			}
			if j > limit {
				continue
			}
			if len(names) <= limit {
				names = append(names, "")
			}
			copy(names[j+1:], names[j:])
			names[j] = name
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(names) > limit {
		names = names[:limit]
		out.NextCursor = []byte(names[len(names)-1])
	}
	for _, name := range names {
		full := path.Join(dir, name)
		if info, err := f.root.Lstat(full); err == nil {
			out.Items = append(out.Items, fileInfo(full, info))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return &guestv1.Response{Result: &guestv1.Response_Files{Files: out}}, nil
}
