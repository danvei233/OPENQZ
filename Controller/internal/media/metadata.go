package media

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	Suffix      = ".meta.json"
	maxMetadata = 64 << 10
)

var validSystemID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

type Metadata struct {
	SystemID    string   `json:"systemId"`
	DisplayName string   `json:"displayName"`
	GuestOS     string   `json:"guestOs"`
	OSType      string   `json:"osType,omitempty"`
	Generation  int      `json:"generation,omitempty"`
	VirtualSize uint64   `json:"virtualSize,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

type Sidecar struct {
	Metadata
	Version  string
	Status   string
	Reason   string
	Modified time.Time
	fields   map[string]json.RawMessage
}

func (m Metadata) validOSType() bool {
	switch m.OSType {
	case "", m.GuestOS:
		return true
	case "debian", "ubuntu", "centos", "almalinux", "rocky":
		return m.GuestOS == "linux"
	}
	return false
}

func (m Metadata) validate(image bool) error {
	switch {
	case !validSystemID.MatchString(m.SystemID):
		return errors.New("请填写系统指纹，以字母或数字开头，可包含字母、数字和 . _ + -")
	case strings.TrimSpace(m.DisplayName) == "" || strings.IndexFunc(m.DisplayName, unicode.IsControl) >= 0:
		return errors.New("请填写有效的显示名称")
	case m.GuestOS != "windows" && m.GuestOS != "linux" && m.GuestOS != "other":
		return errors.New("请选择系统类型：Windows、Linux 或其他")
	case !m.validOSType():
		return errors.New("系统分类与 Guest 系统类型不一致")
	case image && m.Generation != 1 && m.Generation != 2:
		return errors.New("请填写启动代数 1 或 2")
	case image && m.VirtualSize == 0:
		return errors.New("请填写虚拟磁盘容量（字节）")
	}
	return nil
}

// ReadSidecar never consults the media filename, parent folders or legacy
// ownership settings for identity. Only regular sibling files are eligible.
func ReadSidecar(root *os.Root, rel string, image bool) Sidecar {
	name := rel + Suffix
	st, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return Sidecar{Status: "missing", Reason: "缺少同名 .meta.json 文件", Version: "missing"}
	}
	s := Sidecar{Status: "invalid", Reason: "元数据必须是可读的普通文件，大小不超过 64 KiB"}
	if err != nil || !st.Mode().IsRegular() {
		return s
	}
	s.Modified = st.ModTime()
	if st.Size() > maxMetadata {
		return s
	}
	f, err := root.Open(name)
	if err != nil {
		return s
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !os.SameFile(st, current) {
		return s
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMetadata+1))
	if err != nil || len(data) > maxMetadata {
		return s
	}
	s.Reason = "元数据不是有效的 JSON 对象或字段格式错误"
	var decoded struct {
		Metadata
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal(data, &decoded) != nil || json.Unmarshal(data, &s.fields) != nil || s.fields == nil {
		return s
	}
	s.Metadata = decoded.Metadata
	if s.SystemID == "" {
		s.SystemID = decoded.Fingerprint
	} else if decoded.Fingerprint != "" && !strings.EqualFold(s.SystemID, decoded.Fingerprint) {
		s.Reason = "systemId 和 fingerprint 不一致"
		return s
	}
	sum := sha256.Sum256(data)
	s.Version = hex.EncodeToString(sum[:])
	s.GuestOS = strings.ToLower(strings.TrimSpace(s.GuestOS))
	s.OSType = strings.ToLower(strings.TrimSpace(s.OSType))
	s.DisplayName = strings.TrimSpace(s.DisplayName)
	if err := s.validate(image); err != nil {
		s.Status, s.Reason = "incomplete", err.Error()
	} else {
		s.Status, s.Reason = "ready", ""
	}
	return s
}

// UpdateSidecar uses a directory handle scoped to the registered root. Never
// truncate the old file: readers must see either the old or the new document.
func UpdateSidecar(root *os.Root, rel string, expected os.FileInfo, version string, image bool, edit Metadata) error {
	if err := edit.validate(image); err != nil {
		return err
	}
	dir, err := root.OpenRoot(filepath.Dir(rel))
	if err != nil {
		return err
	}
	defer dir.Close()
	base := filepath.Base(rel)
	source, err := dir.Lstat(base)
	if err != nil || !source.Mode().IsRegular() || !os.SameFile(expected, source) {
		return errors.New("介质文件已变动，请刷新后重试")
	}
	cur := ReadSidecar(dir, base, image)
	if version == "" || cur.Version != version {
		return errors.New("元数据已变动或不可编辑，请刷新后重试")
	}
	if cur.fields == nil {
		cur.fields = make(map[string]json.RawMessage)
	}
	if edit.Tags == nil {
		edit.Tags = cur.Tags
	}
	for key := range cur.fields {
		switch strings.ToLower(key) {
		case "systemid", "fingerprint", "displayname", "guestos", "ostype", "tags", "generation", "virtualsize":
			delete(cur.fields, key)
		}
	}
	changes, err := json.Marshal(edit)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(changes, &cur.fields); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cur.fields, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxMetadata {
		return fmt.Errorf("元数据超过 %d KiB", maxMetadata>>10)
	}
	tmp := ".meta-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if latest, err := dir.Lstat(base); err != nil || !os.SameFile(source, latest) || ReadSidecar(dir, base, image).Version != version {
		return errors.New("介质或元数据已变动，请刷新后重试")
	}
	if cur.Status == "missing" {
		return dir.Link(tmp, base+Suffix)
	}
	return dir.Rename(tmp, base+Suffix)
}
