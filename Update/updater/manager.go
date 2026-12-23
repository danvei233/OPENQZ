// Package updater manages master and controller updates. Only the supervisor replaces binaries.
package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"openqz/update/updatesource"
)

type Repository interface {
	LoadUpdateSettings() ([]byte, error)
	SaveUpdateSettings([]byte) error
}
type Settings struct {
	Source    string `json:"source"`
	Channel   string `json:"channel"`
	AutoCheck bool   `json:"auto_check"`
}
type preferences struct {
	Settings Settings
	Accounts map[string]factor
}
type Status struct {
	Current     string                `json:"current"`
	OS          string                `json:"os"`
	Arch        string                `json:"arch"`
	Blocked     string                `json:"blocked"`
	Settings    Settings              `json:"settings"`
	CheckedAt   string                `json:"checked_at"`
	Checking    bool                  `json:"checking"`
	Latest      *updatesource.Release `json:"latest,omitempty"`
	Available   bool                  `json:"available"`
	Message     string                `json:"message"`
	Sources     []updatesource.Status `json:"sources"`
	Task        *Task                 `json:"task,omitempty"`
	History     []Task                `json:"history"`
	Rollback    string                `json:"rollback"`
	TOTPEnabled bool                  `json:"totp_enabled"`
}

type Manager struct {
	product                    updatesource.Product
	mu                         sync.Mutex
	prefs                      preferences
	repo                       Repository
	enrolling                  map[string]enrollment
	attempts                   map[string]limit
	current, dir, exe, blocked string
	checking                   bool
	checkedAt, message         string
	sources                    []updatesource.Status
	latest                     *updatesource.Release
	restart                    chan struct{}
	active                     *Task
	ctx                        context.Context
}

func containerized() bool {
	for _, path := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, e := os.Stat(path); e == nil {
			return true
		}
	}
	b, _ := os.ReadFile("/proc/1/cgroup")
	return os.Getenv("KUBERNETES_SERVICE_HOST") != "" || os.Getenv("container") != "" || strings.Contains(string(b), "docker") || strings.Contains(string(b), "kubepods")
}

func New(version string, repo Repository) (*Manager, error) {
	return newManager(updatesource.Master, version, repo)
}

func NewController(version string, repo Repository) (*Manager, error) {
	return newManager(updatesource.Controller, version, repo)
}

func newManager(product updatesource.Product, version string, repo Repository) (*Manager, error) {
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	m := &Manager{product: product, current: version, exe: exe, dir: workdir(exe, product), repo: repo, restart: make(chan struct{}), ctx: context.Background(),
		prefs: preferences{Settings: Settings{"auto", "release", true}}, enrolling: map[string]enrollment{}, attempts: map[string]limit{}}
	b, e := repo.LoadUpdateSettings()
	if e != nil {
		return nil, e
	}
	if len(b) > 0 {
		if e = json.Unmarshal(b, &m.prefs); e != nil {
			return nil, e
		}
	}
	if m.prefs.Accounts == nil {
		m.prefs.Accounts = map[string]factor{}
	}
	switch {
	case containerized():
		m.blocked = "容器部署请拉取新镜像并重建容器，保留原有数据卷。Docker Compose 可执行 docker compose pull 和 docker compose up -d。"
	case !isRelease(version):
		m.blocked = "当前为开发构建，请使用带版本号的正式安装包启动。"
	case os.Getenv(workerEnv) == "":
		m.blocked = "未检测到更新守护进程，请从正式安装包重新启动服务。"
	case os.Getenv(workerEnv) == "readonly":
		m.blocked = "安装目录不可写，请检查服务账号的目录权限。"
	}
	return m, nil
}

func isRelease(version string) bool { _, e := updatesource.Compare(version, version); return e == nil }
func (m *Manager) Start(ctx context.Context) {
	m.ctx = ctx
	go func() {
		timer := time.NewTicker(6 * time.Hour)
		defer timer.Stop()
		for {
			m.mu.Lock()
			auto := m.prefs.Settings.AutoCheck
			m.mu.Unlock()
			if auto {
				m.Check(ctx)
			}
			select {
			case <-timer.C:
			case <-ctx.Done():
				return
			}
		}
	}()
}
func (m *Manager) Restart() <-chan struct{} { return m.restart }

func (m *Manager) Check(ctx context.Context) error {
	m.mu.Lock()
	if m.checking {
		m.mu.Unlock()
		return errors.New("正在检查更新，请稍后查看结果")
	}
	cfg := m.prefs.Settings
	m.checking = true
	m.mu.Unlock()
	release, statuses, err := m.product.Check(ctx, cfg.Source, cfg.Channel)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checking = false
	if cfg != m.prefs.Settings || ctx.Err() != nil {
		return ctx.Err()
	}
	m.latest, m.sources, m.checkedAt = release, statuses, time.Now().UTC().Format(time.RFC3339)
	m.message = ""
	switch {
	case err != nil:
		m.message = err.Error()
	case cfg.Channel == "release" && strings.Contains(m.current, "-beta.") && (release == nil || !newer(release.Tag, m.current)):
		m.message = "当前 Beta 版本高于可用正式版，不会自动降级，请等待后续正式版发布。"
	case release == nil:
		m.message = "没有适用于当前平台和渠道的已签名版本。"
	}
	return nil
}

func newer(tag, current string) bool {
	diff, e := updatesource.Compare(tag, current)
	return e == nil && diff > 0
}

func (m *Manager) Status(actor string) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Status{Current: m.current, OS: runtime.GOOS, Arch: runtime.GOARCH, Settings: m.prefs.Settings, CheckedAt: m.checkedAt, Checking: m.checking, Blocked: m.blocked,
		Latest: m.latest, Sources: append([]updatesource.Status{}, m.sources...), Message: m.message, History: []Task{}}
	_, s.TOTPEnabled = m.prefs.Accounts[actor]
	s.Available = m.latest != nil && newer(m.latest.Tag, m.current)
	j, e := readJournal(m.dir)
	if e != nil {
		s.Blocked = "无法读取更新记录，请检查安装目录。"
	}
	if j.Backup != nil {
		s.Rollback = j.Backup.Version
	}
	s.History = append(s.History, j.History...)
	if m.active != nil {
		t := *m.active
		s.Task = &t
	} else if j.Active != nil {
		s.Task = j.Active
	} else if len(s.History) > 0 {
		s.Task = &s.History[0]
	}
	return s
}

func (m *Manager) Execute(actor, code, action, version string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.blocked != "" {
		return errors.New(m.blocked)
	}
	if m.active != nil {
		return errBusy
	}
	j, e := readJournal(m.dir)
	if e != nil {
		return e
	}
	if j.Active != nil {
		return errBusy
	}
	switch action {
	case "install":
		if m.latest == nil || m.latest.Tag != version || !newer(version, m.current) {
			return errors.New("版本已变化或不是更高版本，请重新检查更新")
		}
	case "rollback":
		if j.Backup == nil || j.Backup.Version != version {
			return errors.New("没有对应的回滚版本")
		}
	default:
		return errors.New("不支持此更新操作")
	}
	if e = m.authorize(actor, code, false, m.prefs.Settings); e != nil {
		return e
	}
	j.Active = &Task{Action: action, Version: version, Phase: "downloading", Actor: actor, StartedAt: now()}
	if action == "rollback" {
		j.Active.Phase = "verifying"
	}
	if e = j.save(m.dir); e != nil {
		return errors.New("无法写入更新目录，请检查权限")
	}
	m.active = j.Active
	go m.prepare(j, m.latest)
	return nil
}

func (m *Manager) progress(phase, source string, progress int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active.Phase, m.active.Source, m.active.Progress = phase, source, progress
}

func (m *Manager) prepare(j journal, release *updatesource.Release) {
	var data []byte
	var err error
	source := "local"
	if j.Active.Action == "rollback" {
		data, err = j.Backup.read(m.dir)
	} else {
		var path string
		path, source, err = release.Download(m.ctx, m.dir, func(src string, n int) { m.progress("downloading", src, n*75/100) },
			func(path string, sums, sig []byte) error {
				m.mu.Lock()
				m.active.Phase = "verifying"
				m.active.Progress = 80
				m.mu.Unlock()
				var e error
				data, e = trustedPackage(m.product, release.Tag, path, sums, sig)
				return e
			})
		if path != "" {
			os.Remove(path)
		}
	}
	if err == nil {
		m.progress("staging", source, 85)
		j.Original = &fileRef{ID: id(), Version: m.current}
		j.Original.Hash, err = digestPath(m.exe)
		if err == nil {
			j.Candidate = &fileRef{ID: id(), Version: j.Active.Version, Hash: fileDigest(data)}
			err = writeFile(filepath.Join(m.dir, j.Candidate.ID), data)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		j.Active.Phase, j.Active.Progress = "restarting", 90
		if err = j.save(m.dir); err == nil {
			close(m.restart)
			return
		}
	}
	if j.Candidate != nil {
		j.Candidate.remove(m.dir)
	}
	j.finish("failed", fmt.Sprintf("更新准备失败：%v", err))
	if e := j.save(m.dir); e != nil {
		m.blocked = "无法保存更新结果，请检查磁盘空间和权限。"
	}
	m.active = nil
}
