package guestservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"time"

	hostv1 "openqz/controller/sdk/host/v1"
	"openqz/guest-protocol/session"
	guestv1 "openqz/guest-protocol/v1"
)

func fileRequest(op *guestv1.FileRequest) *guestv1.Request {
	return &guestv1.Request{Operation: &guestv1.Request_File{File: op}}
}

func (o *Operations) file(ctx context.Context, scope hostv1.GuestScope, action Operation, rpc *session.RPC, op *guestv1.FileRequest) (*guestv1.Response, error) {
	return o.call(ctx, scope, action, rpc, fileRequest(op))
}

func (o *Operations) UploadStatus(ctx context.Context, scope hostv1.GuestScope, id string) (hostv1.GuestFileTransfer, error) {
	res, err := o.file(ctx, scope, OperationUpload, nil, &guestv1.FileRequest{Operation: &guestv1.FileRequest_UploadStatus{UploadStatus: []byte(id)}})
	if err != nil {
		return hostv1.GuestFileTransfer{}, err
	}
	if res.GetTransfer() == nil {
		return hostv1.GuestFileTransfer{}, errors.New("missing guest upload status")
	}
	return transferInfo("", res.GetTransfer()), nil
}

// FileStream is a native guest transfer. The caller serializes its operations.
type FileStream struct {
	ops    *Operations
	scope  hostv1.GuestScope
	rpc    *session.RPC
	stream uint32
	state  hostv1.GuestFileTransfer
	upload bool
	digest hash.Hash
	eof    bool
}

func (f *FileStream) Done() <-chan struct{}              { return f.rpc.Done() }
func (f *FileStream) Transfer() hostv1.GuestFileTransfer { return f.state }

func (o *Operations) OpenUpload(ctx context.Context, scope hostv1.GuestScope, in hostv1.GuestFileTransfer) (*FileStream, error) {
	rpc, err := o.check(ctx, scope, OperationUpload)
	if err != nil {
		return nil, err
	}
	digest, err := hex.DecodeString(in.Digest)
	if err != nil || len(digest) != sha256.Size || in.Offset > in.Size {
		return nil, errors.New("upload requires a valid SHA-256 and size")
	}
	res, err := o.file(ctx, scope, OperationUpload, rpc, &guestv1.FileRequest{Operation: &guestv1.FileRequest_Upload{Upload: &guestv1.Transfer{
		Path: in.Path, ResumeToken: []byte(in.ID), Offset: in.Offset, TotalSize: &in.Size, Sha256: digest,
	}}})
	if err != nil {
		return nil, err
	}
	state := res.GetTransfer()
	if state == nil || state.GetStreamId() == 0 || len(state.GetResumeToken()) == 0 ||
		state.GetCommittedOffset() != in.Offset || state.GetTotalSize() != in.Size || !bytes.Equal(state.GetSha256(), digest) {
		return nil, errors.New("invalid guest upload acknowledgement")
	}
	return &FileStream{ops: o, scope: scope, rpc: rpc, stream: state.GetStreamId(), state: transferInfo(in.Path, state), upload: true}, nil
}

func (f *FileStream) WriteChunk(ctx context.Context, offset uint64, chunk []byte) (hostv1.GuestFileTransfer, error) {
	if !f.upload || f.state.Published || offset != f.state.Offset ||
		len(chunk) == 0 || len(chunk) > dataChunk || uint64(len(chunk)) > f.state.Size-offset {
		return f.state, errors.New("invalid upload offset or chunk length")
	}
	next := offset + uint64(len(chunk))
	res, err := f.ops.call(ctx, f.scope, OperationUpload, f.rpc, inputRequest(&guestv1.StreamData{
		StreamId: f.stream, Kind: guestv1.StreamData_KIND_FILE, Offset: offset, Data: chunk,
		EndOfStream: next == f.state.Size,
	}))
	if err != nil {
		return f.state, err
	}
	if ack := res.GetTransfer(); ack == nil || ack.GetCommittedOffset() != next {
		return f.state, errors.New("guest did not acknowledge the upload offset")
	}
	f.state.Offset = next
	return f.state, nil
}

func (f *FileStream) Commit(ctx context.Context) (hostv1.GuestFileTransfer, error) {
	if !f.upload || f.state.Offset != f.state.Size {
		return f.state, errors.New("upload is incomplete")
	}
	if f.state.Published {
		return f.state, nil
	}
	res, err := f.ops.file(ctx, f.scope, OperationUpload, f.rpc, &guestv1.FileRequest{Operation: &guestv1.FileRequest_CommitUpload{
		CommitUpload: &guestv1.TransferCommit{ResumeToken: []byte(f.state.ID)},
	}})
	if err != nil {
		return f.state, err
	}
	if committed := res.GetTransfer(); committed == nil || !committed.GetPublished() {
		return f.state, errors.New("guest did not confirm atomic publication")
	}
	f.state.Published = true
	return f.state, nil
}

// Upload returns the transfer ID and last acknowledged offset on failure.
// Readers for resumed transfers start at the supplied offset.
func (o *Operations) Upload(ctx context.Context, scope hostv1.GuestScope, in hostv1.GuestFileTransfer, src io.Reader) (hostv1.GuestFileTransfer, error) {
	if src == nil && in.Offset < in.Size {
		return in, errors.New("upload requires an input reader")
	}
	f, err := o.OpenUpload(ctx, scope, in)
	if err != nil {
		return in, err
	}
	buf := make([]byte, dataChunk)
	for f.state.Offset < f.state.Size {
		if err := ctx.Err(); err != nil {
			return f.state, err
		}
		chunk := buf[:min(dataChunk, f.state.Size-f.state.Offset)]
		if _, err := io.ReadFull(src, chunk); err != nil {
			return f.state, err
		}
		if _, err := f.WriteChunk(ctx, f.state.Offset, chunk); err != nil {
			return f.state, err
		}
	}
	return f.Commit(ctx)
}

func transferInfo(path string, state *guestv1.TransferState) hostv1.GuestFileTransfer {
	return hostv1.GuestFileTransfer{ID: string(state.GetResumeToken()), Path: path, Size: state.GetTotalSize(),
		Offset: state.GetCommittedOffset(), Digest: hex.EncodeToString(state.GetSha256()), Published: state.GetPublished()}
}

func (o *Operations) OpenDownload(ctx context.Context, scope hostv1.GuestScope, in hostv1.GuestFileTransfer) (*FileStream, error) {
	rpc, err := o.check(ctx, scope, OperationDownload)
	if err != nil {
		return nil, err
	}
	digest, err := hex.DecodeString(in.Digest)
	if err != nil || (len(digest) != 0 && len(digest) != sha256.Size) || (in.Offset != 0 && len(digest) == 0) {
		return nil, errors.New("download requires a valid SHA-256 when resuming")
	}
	res, err := o.file(ctx, scope, OperationDownload, rpc, &guestv1.FileRequest{Operation: &guestv1.FileRequest_Download{
		Download: &guestv1.Transfer{Path: in.Path, Offset: in.Offset, Sha256: digest},
	}})
	if err != nil {
		return nil, err
	}
	state := res.GetTransfer()
	if state == nil || state.GetStreamId() == 0 || len(state.GetSha256()) != sha256.Size ||
		state.GetCommittedOffset() != in.Offset || state.GetTotalSize() < in.Offset ||
		(len(digest) != 0 && !bytes.Equal(digest, state.GetSha256())) {
		return nil, errors.New("invalid guest download acknowledgement")
	}
	f := &FileStream{ops: o, scope: scope, rpc: rpc, stream: state.GetStreamId(), state: transferInfo(in.Path, state)}
	if in.Offset == 0 {
		f.digest = sha256.New()
	}
	return f, nil
}

func (f *FileStream) ReadChunk(ctx context.Context, offset uint64) (hostv1.GuestChunk, error) {
	if f.upload || offset != f.state.Offset {
		return hostv1.GuestChunk{}, errors.New("invalid download offset")
	}
	if f.eof {
		return hostv1.GuestChunk{Offset: offset, EOF: true}, nil
	}
	res, err := f.ops.file(ctx, f.scope, OperationDownload, f.rpc, &guestv1.FileRequest{Operation: &guestv1.FileRequest_Read{
		Read: &guestv1.FileRead{StreamId: f.stream, Offset: offset},
	}})
	if err != nil {
		return hostv1.GuestChunk{}, err
	}
	chunk := res.GetData()
	body := chunk.GetData()
	end := chunk.GetEndOfStream()
	if chunk == nil || chunk.GetStreamId() != f.stream || chunk.GetKind() != guestv1.StreamData_KIND_FILE ||
		chunk.GetOffset() != offset || len(body) > dataChunk || uint64(len(body)) > f.state.Size-offset ||
		end != (offset+uint64(len(body)) == f.state.Size) || (len(body) == 0 && !end) {
		return hostv1.GuestChunk{}, errors.New("invalid guest download chunk")
	}
	if f.digest != nil {
		_, _ = f.digest.Write(body)
		if end && hex.EncodeToString(f.digest.Sum(nil)) != f.state.Digest {
			return hostv1.GuestChunk{}, errors.New("download SHA-256 mismatch")
		}
	}
	f.state.Offset += uint64(len(body))
	f.eof = end
	return hostv1.GuestChunk{Data: body, Offset: offset, EOF: end}, nil
}

// Close releases a pinned download. Upload bytes remain staged for resume.
func (f *FileStream) Close() error {
	if f.upload {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req := fileRequest(&guestv1.FileRequest{Operation: &guestv1.FileRequest_CloseDownload{CloseDownload: f.stream}})
	req.OperationScope = f.ops.scopeKey(f.scope)
	res, err := f.rpc.Call(ctx, req)
	if err == nil && res.GetOk() == nil {
		err = errors.New("missing guest download close acknowledgement")
	}
	return err
}

func (o *Operations) Download(ctx context.Context, scope hostv1.GuestScope, in hostv1.GuestFileTransfer, dst io.Writer) (hostv1.GuestFileTransfer, error) {
	if dst == nil {
		return in, errors.New("download requires a writer")
	}
	f, err := o.OpenDownload(ctx, scope, in)
	if err != nil {
		return in, err
	}
	defer f.Close()
	current := f.Transfer()
	for {
		chunk, err := f.ReadChunk(ctx, current.Offset)
		if err != nil {
			return current, err
		}
		n, err := dst.Write(chunk.Data)
		if err == nil && n != len(chunk.Data) {
			err = io.ErrShortWrite
		}
		current.Offset += uint64(n)
		if err != nil {
			return current, err
		}
		if chunk.EOF {
			return current, nil
		}
	}
}

func (o *Operations) StatFile(ctx context.Context, scope hostv1.GuestScope, path string) (hostv1.GuestFileInfo, error) {
	res, err := o.file(ctx, scope, OperationFileStat, nil, &guestv1.FileRequest{Operation: &guestv1.FileRequest_Stat{Stat: path}})
	if err != nil {
		return hostv1.GuestFileInfo{}, err
	}
	return guestFileInfo(res.GetFile())
}

func guestFileInfo(stat *guestv1.FileInfo) (hostv1.GuestFileInfo, error) {
	if stat == nil {
		return hostv1.GuestFileInfo{}, errors.New("missing guest file info")
	}
	return hostv1.GuestFileInfo{Path: stat.GetPath(), Kind: stat.GetKind(), Size: stat.GetSize(),
		ModifiedAt: time.UnixMilli(int64(stat.GetModifiedUnixMillis())).UTC()}, nil
}

func (o *Operations) ListFiles(ctx context.Context, scope hostv1.GuestScope, path string, page hostv1.Page) (hostv1.ResultPage[hostv1.GuestFileInfo], error) {
	var out hostv1.ResultPage[hostv1.GuestFileInfo]
	c, err := base64.RawURLEncoding.DecodeString(page.Cursor)
	if err != nil || page.Limit < 0 || page.Limit > 64 {
		return out, errors.New("invalid guest file page")
	}
	res, err := o.file(ctx, scope, OperationFileList, nil, &guestv1.FileRequest{Operation: &guestv1.FileRequest_List{
		List: &guestv1.DirectoryPage{Path: path, Page: &guestv1.Page{Cursor: c, Limit: uint32(page.Limit)}},
	}})
	if err != nil {
		return out, err
	}
	files := res.GetFiles()
	if files == nil {
		return out, errors.New("missing guest file page")
	}
	out.NextCursor = base64.RawURLEncoding.EncodeToString(files.GetNextCursor())
	for _, item := range files.GetItems() {
		info, err := guestFileInfo(item)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, info)
	}
	return out, nil
}

func (o *Operations) ChangeFile(ctx context.Context, scope hostv1.GuestScope, change hostv1.GuestFileChange) error {
	req := new(guestv1.FileRequest)
	switch change.Action {
	case hostv1.GuestFileMkdir:
		req.Operation = &guestv1.FileRequest_Mkdir{Mkdir: change.Path}
	case hostv1.GuestFileRemove:
		req.Operation = &guestv1.FileRequest_Remove{Remove: change.Path}
	case hostv1.GuestFileRename:
		req.Operation = &guestv1.FileRequest_Rename{Rename: &guestv1.Rename{Source: change.Path, Destination: change.Destination}}
	case hostv1.GuestFileChmod:
		if change.Mode == nil {
			return errors.New("file mode is required")
		}
		req.Operation = &guestv1.FileRequest_Chmod{Chmod: &guestv1.Chmod{Path: change.Path, PosixMode: *change.Mode}}
	default:
		return errors.New("unknown guest file change")
	}
	res, err := o.file(ctx, scope, OperationFileEdit, nil, req)
	if err == nil && res.GetOk() == nil {
		err = errors.New("missing guest file update acknowledgement")
	}
	return err
}

func (o *Operations) ChecksumFile(ctx context.Context, scope hostv1.GuestScope, path string) (string, error) {
	res, err := o.file(ctx, scope, OperationFileHash, nil, &guestv1.FileRequest{Operation: &guestv1.FileRequest_Checksum{Checksum: path}})
	if err != nil {
		return "", err
	}
	if len(res.GetSha256()) != sha256.Size {
		return "", errors.New("invalid guest SHA-256")
	}
	return hex.EncodeToString(res.GetSha256()), nil
}
