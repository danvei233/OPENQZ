package updater

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	selfupdate "github.com/creativeprojects/go-selfupdate"
	"github.com/creativeprojects/go-selfupdate/update"
	"openqz/update/updatesource"
)

//go:embed public.key
var publicKey string

const maxProgram = 512 << 20

func fileDigest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func digestPath(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func trustedPackage(product updatesource.Product, tag, path string, sums, sig []byte) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("内置签名公钥无效")
	}
	return verifyPackage(product, key, tag, path, sums, sig)
}

// The signed tag and schema epoch bind every asset to this release. A package
// that needs a non-backwards-compatible migration requires a manual upgrade.
func verifyPackage(product updatesource.Product, pub ed25519.PublicKey, tag, path string, sums, sig []byte) ([]byte, error) {
	asset := product.Asset()
	if asset == "" {
		return nil, errors.New("未识别的更新目标")
	}
	if !ed25519.Verify(pub, sums, sig) {
		return nil, errors.New("发布者签名验证失败")
	}
	lines := strings.Split(string(sums), "\n")
	if len(lines) < 3 || lines[0] != "# OpenQZ "+tag {
		return nil, errors.New("签名清单与目标版本不匹配")
	}
	if lines[1] != "# update-schema: 1" {
		return nil, errors.New("数据库兼容版本不同，请先备份数据库并手动升级")
	}
	expected := ""
	for _, line := range lines[2:] {
		hash, name, ok := strings.Cut(line, "  ")
		if !ok || name != asset {
			continue
		}
		if expected != "" || len(hash) != 64 {
			return nil, errors.New("签名清单内容无效")
		}
		expected = hash
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return nil, e
	}
	if expected != hex.EncodeToString(h.Sum(nil)) {
		return nil, errors.New("安装包 SHA256 校验失败")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return nil, e
	}
	// Use only a single gzip stream. No archive names are ever used for I/O.
	command := "openqz"
	if product == updatesource.Controller {
		command = "openqz-controller"
	}
	r, e := selfupdate.DecompressCommand(f, asset, command, runtime.GOOS, runtime.GOARCH)
	if e != nil {
		return nil, errors.New("无法打开更新包")
	}
	if closer, ok := r.(io.Closer); ok {
		defer closer.Close()
	}
	data, e := io.ReadAll(io.LimitReader(r, maxProgram+1))
	if e != nil || len(data) == 0 || len(data) > maxProgram {
		return nil, errors.New("更新包损坏或解压后超过 512 MiB")
	}
	return data, nil
}

func replaceBinary(exe, backup string, program []byte) error {
	info, err := os.Lstat(exe)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("目标不是常规文件")
	}
	temp := filepath.Join(filepath.Dir(exe), "."+filepath.Base(exe)+".new")
	// Never allow a pre-existing symlink or hard link at the library's temp path.
	if err = os.Remove(temp); err != nil && !os.IsNotExist(err) {
		return err
	}
	defer os.Remove(temp)
	sum := sha256.Sum256(program)
	return update.Apply(bytes.NewReader(program), update.Options{TargetPath: exe, OldSavePath: backup, TargetMode: info.Mode().Perm(), Checksum: sum[:]})
}

func restoreBinary(exe, backup, digest string) error {
	data, e := os.ReadFile(backup)
	if e != nil {
		return e
	}
	if fileDigest(data) != digest {
		return errors.New("回滚备份校验失败")
	}
	return replaceBinary(exe, "", data)
}
