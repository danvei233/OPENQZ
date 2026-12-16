package operations

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	guestv1 "openqz/guest-protocol/v1"
)

func TestUploadResumeAndAtomicPublication(t *testing.T) {
	dir := t.TempDir()
	f, err := OpenFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	full := []byte("new safe content")
	sum := sha256.Sum256(full)
	size := uint64(len(full))
	name := "result.txt"
	target := filepath.Join(dir, name)
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	transfer := &guestv1.Transfer{Path: name, TotalSize: &size, Sha256: sum[:]}
	upload := func(owner string) *guestv1.Response {
		return f.handle(owner, "connection", &guestv1.FileRequest{Operation: &guestv1.FileRequest_Upload{Upload: transfer}})
	}
	start := upload("owner").GetTransfer()
	if start.GetStreamId() == 0 {
		t.Fatal("upload did not open")
	}
	token := start.GetResumeToken()
	transfer.ResumeToken = token
	send := func(owner string, offset int, body []byte) *guestv1.Response {
		return f.input(owner, &guestv1.StreamData{StreamId: start.GetStreamId(), Offset: uint64(offset), Data: body})
	}
	if got := send("owner", 0, full[:4]).GetTransfer().GetCommittedOffset(); got != 4 {
		t.Fatalf("offset %d", got)
	}
	if send("other", 4, full[4:]).GetError().GetCode() != "not_found" {
		t.Fatal("another grant gained upload access")
	}
	transfer.Offset = 4
	if got := upload("owner").GetTransfer().GetCommittedOffset(); got != 4 {
		t.Fatalf("resume offset %d", got)
	}
	if got := send("owner", 4, full[4:]).GetTransfer().GetCommittedOffset(); got != size {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "original" {
		t.Fatalf("before commit: %q %v", data, err)
	}
	commit := &guestv1.FileRequest{Operation: &guestv1.FileRequest_CommitUpload{CommitUpload: &guestv1.TransferCommit{ResumeToken: token}}}
	for i := 0; i < 2; i++ {
		reply := f.handle("owner", "connection", commit)
		if !reply.GetTransfer().GetPublished() {
			t.Fatal(reply)
		}
	}
	if data, err := os.ReadFile(target); err != nil || !bytes.Equal(data, full) {
		t.Fatalf("after commit: %q %v", data, err)
	}
	res, err := f.openDownload("owner", "connection", &guestv1.Transfer{Path: name, Offset: 4, Sha256: sum[:]})
	if err != nil {
		t.Fatal(err)
	}
	read := &guestv1.FileRead{StreamId: res.GetTransfer().GetStreamId(), Offset: 4}
	if _, err := f.readDownload("other", "connection", read); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("another grant gained download access: %v", err)
	}
	if _, err := f.readDownload("owner", "replacement", read); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("replacement connection inherited download: %v", err)
	}
	out, err := f.readDownload("owner", "connection", read)
	if err != nil || !out.GetData().GetEndOfStream() || !bytes.Equal(out.GetData().GetData(), full[4:]) {
		t.Fatalf("resume response %v, %v", out, err)
	}
	f.closeDownloads("connection")
	read.Offset = size
	if _, err := f.readDownload("owner", "connection", read); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ended connection retained download: %v", err)
	}
	if up, err := f.upload("owner", token); err != nil || !up.published {
		t.Fatalf("download cleanup discarded upload history: %v", err)
	}
}

func TestUploadBadDigestAndPathEscape(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	size := uint64(1)
	req := &guestv1.Transfer{Path: "bad.txt", TotalSize: &size, Sha256: make([]byte, sha256.Size)}
	start, err := f.openUpload("one", req)
	if err != nil {
		t.Fatal(err)
	}
	tr := start.GetTransfer()
	f.input("one", &guestv1.StreamData{StreamId: tr.GetStreamId(), Data: []byte("1")})
	if _, err := f.commit("one", tr.GetResumeToken()); err == nil {
		t.Fatal("bad digest accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, req.Path)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unverified bytes reached destination: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err == nil {
		if file, _, err := f.digest("escape"); err == nil {
			file.Close()
			t.Fatal("workspace escaped through symlink")
		}
	}
	if _, err := f.openUpload("one", &guestv1.Transfer{Path: "../outside.txt"}); err == nil {
		t.Fatal("parent path accepted")
	}
}
