package hostcontrol

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"openqz/domain"
	hostwire "openqz/host-protocol"
)

const pairingTTL = 5 * time.Minute

var (
	ErrInvalid   = domain.ErrPairInvalid
	ErrExpired   = domain.ErrPairExpired
	ErrPending   = domain.ErrPairPending
	ErrAuth      = domain.ErrHostAuth
	ErrLimit     = domain.ErrHostLimit
	ErrOffline   = domain.ErrHostOffline
	ErrCollision = domain.ErrPairCollision
	ErrMissing   = domain.ErrHostMissing
)

type Enrollment struct {
	ID                     int64
	Code                   *string
	Token                  string
	PublicKey              string
	Name                   string
	Platform               string
	ExpiresAt              time.Time
	ClaimedAt              *time.Time
	HostID                 int64
	AreaID, LineID, NodeID int64
}

type Host struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	ReportedName string     `json:"reportedName"`
	Platform     string     `json:"platform"`
	PublicKey    string     `json:"-"`
	Epoch        int64      `json:"-"`
	AreaID       int64      `json:"areaId,omitempty"`
	LineID       int64      `json:"lineId,omitempty"`
	NodeID       int64      `json:"nodeId,omitempty"`
	BoundAt      time.Time  `json:"boundAt"`
	RevokedAt    *time.Time `json:"-"`
	Online       bool       `json:"online"`
}

type Repository interface {
	CreateEnrollment(context.Context, Enrollment, time.Time) (Enrollment, error)
	ClaimEnrollment(context.Context, string, time.Time, int64, int64, int64) (Enrollment, error)
	Enrollment(context.Context, string, time.Time) (Enrollment, error)
	EnrollmentStatus(context.Context, int64, time.Time) (Enrollment, error)
	Activate(context.Context, Enrollment, Host, time.Time) (Host, error)
	ActiveHost(context.Context, int64) (Host, error)
	Hosts(context.Context) ([]Host, error)
	SaveDisplayName(context.Context, int64, string) error
	SavePlacement(context.Context, int64, int64, int64, int64) error
	PlacementNode(context.Context, int64) (string, int64, error)
	Revoke(context.Context, int64, time.Time) error
	Catalog(context.Context, string) ([]map[string]any, error)
}

func (s *Service) ResourceIDs(ctx context.Context, hostID int64, count int) ([]int64, error) {
	if count < 1 || count > 16 {
		return nil, ErrInvalid
	}
	if _, err := s.repo.ActiveHost(ctx, hostID); err != nil {
		return nil, err
	}
	allocator, ok := s.repo.(interface {
		ResourceIDs(context.Context, int) ([]int64, error)
	})
	if !ok {
		return nil, errors.New("host resource ID allocator is unavailable")
	}
	return allocator.ResourceIDs(ctx, count)
}

type Service struct {
	repo        Repository
	key         []byte
	id          string
	now         func() time.Time
	mu          sync.Mutex
	rates       map[string]rate
	lastCleanup time.Time
}

type rate struct {
	start time.Time
	count int
}

func New(repo Repository, secret []byte, now func() time.Time) (*Service, error) {
	if len(secret) < 32 {
		return nil, errors.New("host control requires a 32-byte master secret")
	}
	if now == nil {
		now = time.Now
	}
	s := &Service{repo: repo, key: append([]byte(nil), secret...), now: now, rates: map[string]rate{}}
	s.id = s.digest("master", "")
	return s, nil
}

func (s *Service) digest(scope, value string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("openqz-host-v1:" + scope + "\x00" + value))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Service) allow(key string, limit int, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.lastCleanup) >= time.Minute {
		for k, v := range s.rates {
			if now.Sub(v.start) >= time.Minute {
				delete(s.rates, k)
			}
		}
		s.lastCleanup = now
	}
	r := s.rates[key]
	if r.start.IsZero() && len(s.rates) >= 2048 {
		return false
	}
	if now.Sub(r.start) >= time.Minute {
		r = rate{start: now}
	}
	if r.count >= limit {
		return false
	}
	r.count++
	s.rates[key] = r
	return true
}

func (s *Service) Offer(ctx context.Context, source string, input hostwire.Offer) (hostwire.Pairing, error) {
	now := s.now().UTC()
	if !s.allow("offers", 50, now) || !s.allow("offer:"+source, 12, now) {
		return hostwire.Pairing{}, ErrLimit
	}
	_, keyErr := hostwire.Decode(input.PublicKey, ed25519.PublicKeySize)
	name := strings.TrimSpace(input.Name)
	if keyErr != nil || len(name) == 0 || len(name) > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 ||
		(input.Platform != "hyperv" && input.Platform != "kvm") {
		return hostwire.Pairing{}, ErrInvalid
	}
	token, err := hostwire.Random()
	if err != nil {
		return hostwire.Pairing{}, err
	}
	for range 5 {
		number, err := rand.Int(rand.Reader, big.NewInt(1000000))
		if err != nil {
			return hostwire.Pairing{}, err
		}
		code := fmt.Sprintf("%06d", number.Int64())
		hash := s.digest("code", code)
		record, err := s.repo.CreateEnrollment(ctx, Enrollment{
			Code: &hash, Token: s.digest("token", token), PublicKey: input.PublicKey,
			Name: name, Platform: input.Platform, ExpiresAt: now.Add(pairingTTL),
		}, now)
		if errors.Is(err, ErrCollision) {
			continue
		}
		if err != nil {
			return hostwire.Pairing{}, err
		}
		return hostwire.Pairing{PairingID: record.ID, Master: s.id, Token: token, Code: code, ExpiresAt: record.ExpiresAt}, nil
	}
	return hostwire.Pairing{}, ErrLimit
}

func (s *Service) Claim(ctx context.Context, actor, code string) (hostwire.Claim, error) {
	return s.ClaimAt(ctx, actor, code, 0, 0, 0)
}
func (s *Service) ClaimAt(ctx context.Context, actor, code string, area, line, node int64) (hostwire.Claim, error) {
	now := s.now().UTC()
	if !s.allow("claims", 50, now) || !s.allow("claim:"+actor, 10, now) {
		return hostwire.Claim{}, ErrLimit
	}
	if len(code) != 6 || strings.IndexFunc(code, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return hostwire.Claim{}, ErrInvalid
	}
	if area != 0 || line != 0 || node != 0 {
		if area < 1 || line < 1 || node < 0 {
			return hostwire.Claim{}, ErrInvalid
		}
		if err := s.validateLine(ctx, area, line); err != nil {
			return hostwire.Claim{}, err
		}
	}
	row, err := s.repo.ClaimEnrollment(ctx, s.digest("code", code), now, area, line, node)
	if errors.Is(err, ErrMissing) {
		err = ErrExpired
	}
	return hostwire.Claim{PairingID: row.ID, HostID: row.HostID}, err
}

func (s *Service) Status(ctx context.Context, id int64) (hostwire.Claim, error) {
	row, err := s.repo.EnrollmentStatus(ctx, id, s.now().UTC())
	if errors.Is(err, ErrMissing) {
		err = ErrExpired
	}
	return hostwire.Claim{PairingID: row.ID, HostID: row.HostID}, err
}

func (s *Service) Proof(ctx context.Context, token, signature string) (hostwire.Binding, error) {
	now := s.now().UTC()
	if _, err := hostwire.Decode(token, 32); err != nil {
		return hostwire.Binding{}, ErrAuth
	}
	row, err := s.repo.Enrollment(ctx, s.digest("token", token), now)
	if errors.Is(err, ErrMissing) {
		return hostwire.Binding{}, ErrAuth
	}
	if err != nil {
		return hostwire.Binding{}, err
	}
	return s.prove(ctx, row, token, signature, now)
}

func (s *Service) prove(ctx context.Context, row Enrollment, token, signature string, now time.Time) (hostwire.Binding, error) {
	p := hostwire.Pairing{PairingID: row.ID, Master: s.id, Token: token}
	if !hostwire.Check(row.PublicKey, p.Proof(), signature) {
		return hostwire.Binding{}, ErrAuth
	}
	if row.ClaimedAt == nil {
		return hostwire.Binding{}, ErrPending
	}
	area, line := row.AreaID, row.LineID
	if row.HostID == 0 && area == 0 && line == 0 {
		areas, e := s.repo.Catalog(ctx, "areas")
		if e != nil {
			return hostwire.Binding{}, e
		}
		lines, e := s.repo.Catalog(ctx, "lines")
		if e != nil {
			return hostwire.Binding{}, e
		}
		area, line = defaults(areas, lines)
	}
	host, err := s.repo.Activate(ctx, row, Host{Name: row.Name, Platform: row.Platform, PublicKey: row.PublicKey,
		Epoch: 1, AreaID: area, LineID: line, NodeID: row.NodeID, BoundAt: now}, now)
	if errors.Is(err, ErrMissing) {
		return hostwire.Binding{}, ErrAuth
	}
	if err != nil {
		return hostwire.Binding{}, err
	}
	return hostwire.Binding{HostID: host.ID, Epoch: host.Epoch, Master: s.id}, nil
}

func (s *Service) Authenticate(ctx context.Context, msg hostwire.Message, challenge string) error {
	b := msg.Binding
	if msg.Version != hostwire.Version || (msg.Kind != "authenticate" && msg.Kind != "verify" && msg.Kind != "unbind") || b.Master != s.id || b.HostID < 1 || b.Epoch < 1 {
		return ErrAuth
	}
	host, err := s.repo.ActiveHost(ctx, b.HostID)
	if err != nil {
		return err
	}
	if host.Epoch != b.Epoch || !hostwire.Check(host.PublicKey, b.Proof(challenge, msg.Kind), msg.Signature) {
		return ErrAuth
	}
	return nil
}

func (s *Service) Hosts(ctx context.Context) ([]Host, error) { return s.repo.Hosts(ctx) }

func (s *Service) Revoke(ctx context.Context, id int64) error {
	return s.repo.Revoke(ctx, id, s.now().UTC())
}

func (s *Service) Validate(ctx context.Context, b hostwire.Binding) error {
	host, err := s.repo.ActiveHost(ctx, b.HostID)
	if err != nil {
		return err
	}
	if host.Epoch != b.Epoch {
		return ErrAuth
	}
	return nil
}

func (s *Service) Rename(ctx context.Context, id int64, name string) error {
	name = strings.TrimSpace(name)
	if id < 1 || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return domain.ErrHostName
	}
	return s.repo.SaveDisplayName(ctx, id, name)
}

func (s *Service) Placement(ctx context.Context, id, area, line, node int64) error {
	if id < 1 || node < 0 || area < 0 || line < 0 || (line != 0 && area == 0) {
		return ErrInvalid
	}
	if err := s.validateLine(ctx, area, line); err != nil {
		return err
	}
	if node != 0 {
		h, err := s.repo.ActiveHost(ctx, id)
		if err != nil {
			return err
		}
		platform, lineID, err := s.repo.PlacementNode(ctx, node)
		if err != nil {
			return err
		}
		if line == 0 || lineID != line || platform != h.Platform {
			return domain.ErrPlacement
		}
	}
	return s.repo.SavePlacement(ctx, id, area, line, node)
}
func (s *Service) validateLine(ctx context.Context, area, line int64) error {
	for _, p := range []struct {
		kind string
		id   int64
	}{{"areas", area}, {"lines", line}} {
		if p.id == 0 {
			continue
		}
		rows, err := s.repo.Catalog(ctx, p.kind)
		if err != nil {
			return err
		}
		found := false
		for _, r := range rows {
			found = found || (!disabled(r) && numeric(r["id"]) == p.id && (p.kind != "lines" || numeric(r["areaId"]) == area))
		}
		if !found {
			return ErrInvalid
		}
	}
	return nil
}

func disabled(r map[string]any) bool { return r["disabled"] == true }
func numeric(v any) int64 {
	switch n := v.(type) {
	case string:
		id, _ := strconv.ParseInt(n, 10, 64)
		return id
	case float64:
		return int64(n)
	case int64:
		return n
	}
	return 0
}
func defaults(areas, lines []map[string]any) (area, line int64) {
	for _, rows := range [][]map[string]any{areas, lines} {
		sort.SliceStable(rows, func(i, j int) bool {
			if a, b := numeric(rows[i]["sort"]), numeric(rows[j]["sort"]); a != b {
				return a < b
			}
			return numeric(rows[i]["id"]) < numeric(rows[j]["id"])
		})
	}
	for _, row := range areas {
		if !disabled(row) && numeric(row["id"]) > 0 {
			area = numeric(row["id"])
			break
		}
	}
	for _, row := range lines {
		if area > 0 && !disabled(row) && numeric(row["areaId"]) == area && numeric(row["id"]) > 0 {
			line = numeric(row["id"])
			break
		}
	}
	return
}
