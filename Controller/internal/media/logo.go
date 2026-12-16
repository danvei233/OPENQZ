package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"

	"openqz/controller/internal/bundle"
)

const maxPNG = 2 << 20

// Logos is a disk-backed cache of normalized PNGs, shared by the plugin catalog.
type Logos string

func (l Logos) Put(data []byte) (string, error) {
	if len(data) == 0 || len(data) > bundle.MaxLogo {
		return "", errors.New("logo must be between 1 byte and 512 KiB")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 512 || cfg.Height > 512 {
		return "", errors.New("logo must be a PNG, JPEG or GIF up to 512 × 512")
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", errors.New("invalid logo image")
	}
	var normalized bytes.Buffer
	if err = png.Encode(&normalized, im); err != nil {
		return "", err
	}
	digest := sha256.Sum256(normalized.Bytes())
	key := hex.EncodeToString(digest[:])
	dir := string(l)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, key+".png")
	if _, err = l.Get(key); err == nil {
		return key, nil
	}
	tmp, err := os.CreateTemp(dir, ".logo-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(normalized.Bytes())
	closeErr := tmp.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = os.Rename(tmp.Name(), dst); err != nil {
		if _, check := l.Get(key); check != nil {
			return "", err
		}
	}
	return key, nil
}

func (l Logos) Get(key string) ([]byte, error) {
	if len(key) != 64 {
		return nil, os.ErrNotExist
	}
	if decoded, e := hex.DecodeString(key); e != nil || key != hex.EncodeToString(decoded) {
		return nil, os.ErrNotExist
	}
	f, e := os.Open(filepath.Join(string(l), key+".png"))
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxPNG+1))
	if e != nil {
		return nil, e
	}
	sum := sha256.Sum256(b)
	if len(b) > maxPNG || hex.EncodeToString(sum[:]) != key {
		return nil, errors.New("logo cache digest mismatch")
	}
	return b, nil
}
