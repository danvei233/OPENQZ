package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Transport      string   `toml:"transport"`
	ControlPort    uint32   `toml:"control_port"`
	EnrollmentPort uint32   `toml:"enrollment_port"`
	RescuePort     uint32   `toml:"rescue_port"`
	RescuePorts    []uint16 `toml:"rescue_ports"`
	RescueAllPorts bool     `toml:"rescue_all_ports"`
	AllowExec      bool     `toml:"allow_exec"`
	AllowTerminal  bool     `toml:"allow_terminal"`
	FileRoot       string   `toml:"file_root"`
	FilePort       uint32   `toml:"file_port"`
	ReleaseKey     string   `toml:"release_public_key"`
	PeerCA         string   `toml:"peer_ca"`
	Certificate    string   `toml:"certificate"`
	PrivateKey     string   `toml:"private_key"`
	HostName       string   `toml:"host_name"`
	HostCertSHA256 string   `toml:"host_cert_sha256"`
	ConfigPath     string   `toml:"-"`
}

func Load(path string) (Config, error) {
	var cfg Config
	path, err := filepath.Abs(path)
	if err != nil {
		return cfg, err
	}
	f, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	const maxConfigBytes = 32 * 1024
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return cfg, err
	}
	if len(data) > maxConfigBytes {
		return cfg, errors.New("guest configuration exceeds size limit")
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("invalid guest configuration: %w", err)
	}
	if cfg.Transport == "" {
		cfg.Transport = "auto"
	}
	if cfg.ControlPort == 0 || cfg.ControlPort == ^uint32(0) {
		return cfg, errors.New("control_port must be configured")
	}
	if cfg.EnrollmentPort != 0 && (cfg.EnrollmentPort == cfg.ControlPort ||
		cfg.EnrollmentPort == cfg.RescuePort || cfg.EnrollmentPort == cfg.FilePort ||
		cfg.EnrollmentPort == ^uint32(0)) {
		return cfg, errors.New("enrollment_port must be a separate valid native port")
	}
	if cfg.RescuePort != 0 && (cfg.RescuePort == cfg.ControlPort || cfg.RescuePort == ^uint32(0) || cfg.RescueAllPorts == (len(cfg.RescuePorts) != 0)) {
		return cfg, errors.New("请指定独立的灾备通道端口，并在端口列表与全部端口之间选择一项")
	}
	if cfg.RescuePort == 0 && (len(cfg.RescuePorts) != 0 || cfg.RescueAllPorts) {
		return cfg, errors.New("请先配置灾备通道端口")
	}
	if cfg.FileRoot != "" && !filepath.IsAbs(cfg.FileRoot) {
		return cfg, errors.New("file_root must be an absolute path to a dedicated directory")
	}
	if cfg.FilePort != 0 && (cfg.FilePort == cfg.ControlPort || cfg.FilePort == cfg.RescuePort || cfg.FilePort == ^uint32(0) || cfg.FileRoot == "") {
		return cfg, errors.New("file_port requires a separate native port and file_root")
	}
	seen := make(map[uint16]bool, len(cfg.RescuePorts))
	for _, port := range cfg.RescuePorts {
		if port == 0 || seen[port] {
			return cfg, errors.New("rescue_ports requires unique, nonzero port numbers")
		}
		seen[port] = true
	}
	credentialsConfigured := 0
	for _, entry := range []struct {
		name  string
		value *string
	}{{"peer_ca", &cfg.PeerCA}, {"certificate", &cfg.Certificate}, {"private_key", &cfg.PrivateKey}} {
		if strings.TrimSpace(*entry.value) == "" {
			continue
		}
		credentialsConfigured++
		if filepath.IsAbs(*entry.value) {
			continue
		}
		if filepath.VolumeName(*entry.value) != "" {
			return cfg, fmt.Errorf("%s requires a fully qualified or relative path", entry.name)
		}
		*entry.value = filepath.Join(filepath.Dir(path), *entry.value)
	}
	cfg.ConfigPath = path
	if cfg.EnrollmentPort == 0 && credentialsConfigured != 3 {
		return cfg, errors.New("peer_ca, certificate and private_key must be configured")
	}
	if cfg.EnrollmentPort != 0 && credentialsConfigured != 0 && credentialsConfigured != 3 {
		return cfg, errors.New("configure all Guest credentials or enable first enrollment with none")
	}
	if cfg.EnrollmentPort != 0 && credentialsConfigured == 0 {
		identityDir := filepath.Join(filepath.Dir(path), "guest-identity")
		cfg.PeerCA = filepath.Join(identityDir, "ca.pem")
		cfg.Certificate = filepath.Join(identityDir, "certificate.pem")
		cfg.PrivateKey = filepath.Join(identityDir, "private-key.pem")
	}
	if cfg.ReleaseKey != "" {
		if cfg.FileRoot == "" {
			return cfg, errors.New("release_public_key requires file_root for staged artifacts")
		}
		if !filepath.IsAbs(cfg.ReleaseKey) {
			if filepath.VolumeName(cfg.ReleaseKey) != "" {
				return cfg, errors.New("release_public_key requires a fully qualified or relative path")
			}
			cfg.ReleaseKey = filepath.Join(filepath.Dir(path), cfg.ReleaseKey)
		}
	}
	return cfg, nil
}

// ValidateWorkspace keeps file-only callers away from the Agent binary,
// credentials, Supervisor state and update signing trust.
func (c Config) ValidateWorkspace(protected ...string) error {
	if c.FileRoot == "" {
		return nil
	}
	root, err := filepath.EvalSymlinks(c.FileRoot)
	if err != nil {
		return fmt.Errorf("resolve guest file workspace: %w", err)
	}
	within := func(parent, name string) bool {
		if runtime.GOOS == "windows" {
			parent, name = strings.ToLower(parent), strings.ToLower(name)
		}
		rel, err := filepath.Rel(parent, name)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	for _, path := range append(protected, c.PeerCA, c.Certificate, c.PrivateKey, c.ReleaseKey) {
		if path == "" {
			continue
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if within(c.FileRoot, abs) || within(root, abs) {
			return errors.New("guest file workspace overlaps a protected component")
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && c.EnrollmentPort != 0 {
				continue
			}
			return fmt.Errorf("resolve protected guest component: %w", err)
		}
		if within(root, resolved) {
			return errors.New("guest file workspace overlaps a protected component")
		}
	}
	return nil
}
