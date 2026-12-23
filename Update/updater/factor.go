package updater

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

var errBusy = errors.New("已有更新任务正在执行")

type factor struct {
	Secret string
	Last   int64
}
type enrollment struct {
	secret string
	until  time.Time
}
type limit struct {
	window time.Time
	count  int
}

func (m *Manager) try(actor string) error {
	now := time.Now()
	l := m.attempts[actor]
	if now.Sub(l.window) >= time.Minute {
		l = limit{window: now}
	}
	if l.count >= 5 {
		return errors.New("验证次数过多，请稍后再试")
	}
	l.count++
	m.attempts[actor] = l
	return nil
}

func (m *Manager) AllowPasswordAttempt(actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.try(actor)
}

func (m *Manager) Enroll(actor string) (*otp.Key, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.prefs.Accounts[actor]; ok {
		return nil, errors.New("该管理员已绑定验证器")
	}
	key, e := totp.Generate(totp.GenerateOpts{Issuer: "OpenQZ", AccountName: actor})
	if e != nil {
		return nil, e
	}
	m.enrolling[actor] = enrollment{key.Secret(), time.Now().Add(5 * time.Minute)}
	return key, nil
}

func (m *Manager) Configure(actor, code string, cfg Settings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil {
		return errBusy
	}
	if (cfg.Source != "auto" && cfg.Source != "cnb" && cfg.Source != "github") || (cfg.Channel != "release" && cfg.Channel != "beta") {
		return errors.New("请选择有效的更新源和渠道")
	}
	old := m.prefs.Settings
	if e := m.authorize(actor, code, true, cfg); e != nil {
		return e
	}
	if old.Source != cfg.Source || old.Channel != cfg.Channel {
		m.latest = nil
		m.sources = nil
		m.checkedAt = ""
		m.message = "更新设置已更改，请检查更新。"
	}
	return nil
}

// Persist the used time step and any settings change in the same encrypted row.
func (m *Manager) authorize(actor, code string, allowEnrollment bool, cfg Settings) error {
	if e := m.try(actor); e != nil {
		return e
	}
	f, ok := m.prefs.Accounts[actor]
	now := time.Now()
	if !ok {
		pending := m.enrolling[actor]
		if !allowEnrollment || pending.secret == "" || !now.Before(pending.until) {
			return errors.New("请先绑定验证器，绑定请求有效期为 5 分钟")
		}
		f.Secret = pending.secret
	}
	var step int64
	for _, offset := range []int64{0, -1, 1} {
		at := now.Unix()/30 + offset
		expected, e := totp.GenerateCode(f.Secret, time.Unix(at*30, 0))
		if e == nil && subtle.ConstantTimeCompare([]byte(code), []byte(expected)) == 1 {
			if at <= f.Last {
				return errors.New("动态验证码已使用，请等待下一个验证码")
			}
			step = at
			break
		}
	}
	if step == 0 {
		return errors.New("动态验证码错误或已过期")
	}
	f.Last = step
	next := preferences{cfg, maps.Clone(m.prefs.Accounts)}
	next.Accounts[actor] = f
	data, e := json.Marshal(next)
	if e != nil {
		return e
	}
	if e = m.repo.SaveUpdateSettings(data); e != nil {
		return errors.New("无法保存验证状态，请检查数据库")
	}
	m.prefs = next
	delete(m.enrolling, actor)
	delete(m.attempts, actor)
	return nil
}
