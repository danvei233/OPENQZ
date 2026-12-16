package hostcontrol

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	hostwire "openqz/host-protocol"
)

type state struct {
	Origin     string           `json:"origin"`
	PrivateKey string           `json:"privateKey"`
	Binding    hostwire.Binding `json:"binding"`
}

type Client struct {
	base string
	http *http.Client
}

func New(masterURL string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(masterURL))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" ||
		(u.EscapedPath() != "/" && u.EscapedPath() != "") {
		return nil, errors.New("provide an HTTPS master origin")
	}
	return &Client{base: "https://" + u.Host, http: &http.Client{
		Timeout:       12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *Client) Pair(ctx context.Context, path, name, platform string, notify func(hostwire.Pairing)) (hostwire.Binding, error) {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return hostwire.Binding{}, err
		}
		return hostwire.Binding{}, errors.New("controller state already exists; unbind it before pairing")
	}
	key, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return hostwire.Binding{}, err
	}
	var p hostwire.Pairing
	s, err := c.post(ctx, hostwire.Enrollment, hostwire.Offer{PublicKey: hostwire.Encode(key), Name: name, Platform: platform}, &p)
	if err != nil {
		return hostwire.Binding{}, err
	}
	if s != http.StatusCreated || len(p.Code) != 6 || p.PairingID < 1 || len(p.Master) != 64 {
		return hostwire.Binding{}, errors.New("master returned an invalid pairing")
	}
	if _, err := hostwire.Decode(p.Token, 32); err != nil {
		return hostwire.Binding{}, err
	}
	pairCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	notify(p)
	proof := struct {
		Token     string `json:"token"`
		Signature string `json:"signature"`
	}{p.Token, hostwire.Encode(ed25519.Sign(privateKey, p.Proof()))}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		var binding hostwire.Binding
		s, err := c.post(pairCtx, hostwire.Proof, proof, &binding)
		if err == nil {
			if s != http.StatusOK || binding.Master != p.Master || binding.HostID < 1 || binding.Epoch < 1 {
				return hostwire.Binding{}, errors.New("master returned an invalid binding")
			}
			value := state{Origin: c.base, PrivateKey: hostwire.Encode(privateKey.Seed()), Binding: binding}
			return binding, saveNew(path, value)
		}
		if s != http.StatusConflict && s != http.StatusTooManyRequests && s != 0 && s < 500 {
			return hostwire.Binding{}, err
		}
		select {
		case <-pairCtx.Done():
			return hostwire.Binding{}, pairCtx.Err()
		case <-tick.C:
		}
	}
}

func saveNew(path string, value state) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	writeErr := json.NewEncoder(f).Encode(value)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	err = errors.Join(writeErr, f.Close())
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func Load(path string) (*Client, Identity, error) {
	if err := CheckFile(path); err != nil {
		return nil, Identity{}, err
	}
	v, err := os.Open(path)
	if err != nil {
		return nil, Identity{}, err
	}
	defer v.Close()
	data, err := io.ReadAll(io.LimitReader(v, 4097))
	var st state
	if err != nil || len(data) > 4096 || hostwire.Strict(data, &st) != nil {
		return nil, Identity{}, errors.New("invalid controller identity file")
	}
	key, err := hostwire.Decode(st.PrivateKey, ed25519.SeedSize)
	if err != nil || st.Binding.HostID <= 0 || st.Binding.Epoch <= 0 || len(st.Binding.Master) != 64 {
		return nil, Identity{}, errors.New("invalid controller identity")
	}
	c, err := New(st.Origin)
	return c, Identity{Binding: st.Binding, key: ed25519.NewKeyFromSeed(key)}, err
}

func RemoveIdentity(path string) error {
	if err := CheckFile(path); err != nil {
		return err
	}
	return os.Remove(path)
}

// ChangeOrigin preserves the installation identity and validates the binding
// at the new origin before changing local state.
func ChangeOrigin(ctx context.Context, path, masterURL string) error {
	_, identity, err := Load(path)
	if err != nil {
		return err
	}
	c, err := New(masterURL)
	if err != nil {
		return err
	}
	if _, err := c.connect(ctx, identity, nil); err != nil {
		return err
	}
	data := state{Origin: c.base, PrivateKey: hostwire.Encode(identity.key.Seed()), Binding: identity.Binding}
	f, err := os.CreateTemp(filepath.Dir(path), ".identity-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return replaceIdentity(f.Name(), path)
}

func (c *Client) post(ctx context.Context, path string, data, out any) (int, error) {
	p, err := json.Marshal(data)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(p))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 8193))
	if err != nil || len(body) > 8192 {
		return res.StatusCode, errors.New("master response was incomplete or too large")
	}
	if res.StatusCode >= 300 {
		var response struct{ Error string }
		_ = json.Unmarshal(body, &response)
		return res.StatusCode, fmt.Errorf("master HTTP %d: %s", res.StatusCode, response.Error)
	}
	return res.StatusCode, hostwire.Strict(body, out)
}
