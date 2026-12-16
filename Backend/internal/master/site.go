package master

import (
	"context"
	"net/url"
	"strings"
)

type SiteSettings struct {
	Title       string `json:"title" binding:"required,max=120"`
	Keywords    string `json:"keywords" binding:"max=512"`
	Description string `json:"description" binding:"max=1024"`
	Phone       string `json:"phone" binding:"max=80"`
	QQ          string `json:"qq" binding:"max=80"`
	Email       string `json:"email" binding:"omitempty,email,max=254"`
	Address     string `json:"address" binding:"max=512"`
	Logo        string `json:"logo" binding:"max=2048"`
	Background  string `json:"background" binding:"max=2048"`
}

func DefaultSiteSettings() SiteSettings {
	return SiteSettings{Title: "OpenQZ"}
}

func (s *Service) SiteSettings(ctx context.Context) (SiteSettings, error) {
	return s.repo.SiteSettings(ctx)
}

func validImageURL(value string) bool {
	if value == "" {
		return true
	}
	if strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") {
		return !strings.ContainsAny(value, "\r\n\\")
	}
	parsed, err := url.Parse(value)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" && parsed.User == nil
}

func (s *Service) SaveSiteSettings(ctx context.Context, settings SiteSettings) error {
	settings.Title = strings.TrimSpace(settings.Title)
	settings.Logo = strings.TrimSpace(settings.Logo)
	settings.Background = strings.TrimSpace(settings.Background)
	if settings.Title == "" || !validImageURL(settings.Logo) || !validImageURL(settings.Background) {
		return ErrInvalid
	}
	return s.repo.SaveSiteSettings(ctx, settings)
}
