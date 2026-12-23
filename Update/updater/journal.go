package updater

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"openqz/update/updatesource"
)

type Task struct {
	Action     string `json:"action"`
	Version    string `json:"version"`
	Phase      string `json:"phase"`
	Progress   int    `json:"progress"`
	Error      string `json:"error"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
	Source     string `json:"source"`
	Actor      string `json:"actor"`
}

type fileRef struct{ ID, Version, Hash string }
type journal struct {
	Active                      *Task
	Candidate, Original, Backup *fileRef
	History                     []Task
}

func id() string  { var v [16]byte; rand.Read(v[:]); return hex.EncodeToString(v[:]) }
func now() string { return time.Now().UTC().Format(time.RFC3339) }

// Keep rollback binaries and locks separate even if both services share a folder.
func workdir(exe string, product updatesource.Product) string {
	if product == updatesource.Controller {
		return filepath.Join(filepath.Dir(exe), ".openqz-controller-update")
	}
	return filepath.Join(filepath.Dir(exe), ".openqz-update")
}
func (r fileRef) valid() bool {
	_, e := hex.DecodeString(r.ID)
	return e == nil && len(r.ID) == 32 && len(r.Hash) == 64 && isRelease(r.Version)
}
func (r fileRef) read(dir string) ([]byte, error) {
	if !r.valid() {
		return nil, errors.New("无效的程序记录")
	}
	path := filepath.Join(dir, r.ID)
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > maxProgram {
		return nil, errors.New("找不到可用的程序文件")
	}
	b, e := os.ReadFile(path)
	if e != nil || fileDigest(b) != r.Hash {
		return nil, errors.New("本地程序校验失败")
	}
	return b, nil
}
func (r fileRef) remove(dir string) {
	if r.valid() {
		_ = os.Remove(filepath.Join(dir, r.ID))
	}
}

func writeFile(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".writing-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	// Windows readers can briefly exclude a rename while the UI polls this
	// journal. Keep the previous file intact; never truncate it in place.
	for attempt := 0; ; attempt++ {
		e = os.Rename(f.Name(), path)
		if e == nil || runtime.GOOS != "windows" || attempt == 10 {
			return e
		}
		time.Sleep(time.Duration(attempt+1) * 20 * time.Millisecond)
	}
}
func (j journal) save(dir string) error {
	b, e := json.Marshal(j)
	if e != nil {
		return e
	}
	return writeFile(filepath.Join(dir, "state.json"), b)
}
func readJournal(dir string) (journal, error) {
	var j journal
	b, e := os.ReadFile(filepath.Join(dir, "state.json"))
	if os.IsNotExist(e) {
		return j, nil
	}
	if e != nil {
		return j, e
	}
	if e = json.Unmarshal(b, &j); e != nil {
		return journal{}, e
	}
	for _, r := range []*fileRef{j.Candidate, j.Original, j.Backup} {
		if r != nil && !r.valid() {
			return journal{}, errors.New("更新记录损坏")
		}
	}
	return j, nil
}
func (j *journal) finish(phase, reason string) {
	t := *j.Active
	t.Phase = phase
	t.Error = reason
	t.FinishedAt = now()
	if phase == "success" {
		t.Progress = 100
	}
	j.History = append([]Task{t}, j.History...)
	if len(j.History) > 50 {
		j.History = j.History[:50]
	}
	j.Active, j.Original, j.Candidate = nil, nil, nil
}
