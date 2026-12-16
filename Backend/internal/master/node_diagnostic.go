package master

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NodeResponseMessage preserves a node's error text for display in task and
// API responses. Only the message is passed here, never an entire JSON payload.
func NodeResponseMessage(message string, secrets ...string) string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		if jsonSecret, err := json.Marshal(secret); err == nil {
			message = strings.ReplaceAll(message, string(jsonSecret[1:len(jsonSecret)-1]), "[redacted]")
		}
		message = strings.ReplaceAll(message, url.QueryEscape(secret), "[redacted]")
		message = strings.ReplaceAll(message, secret, "[redacted]")
	}
	message = strings.ToValidUTF8(message, "�")
	message = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, message)
	message = strings.Join(strings.Fields(message), " ")
	const maxRunes = 700
	if utf8.RuneCountInString(message) > maxRunes {
		message = string([]rune(message)[:maxRunes]) + "…"
	}
	return message
}

func (s *Service) callbackDiagnostic(ctx context.Context, t Task, message string) string {
	secrets := []string{t.CallbackKey}
	source := t.SourceNodeID
	instance, err := s.repo.Instance(ctx, t.InstanceID)
	if err == nil && source == "" {
		source = instance.NodeID
	}
	for _, id := range []string{source, t.TargetNodeID} {
		if id != "" {
			if node, err := s.repo.Node(ctx, id); err == nil {
				secrets = append(secrets, node.APIKey)
			}
		}
	}
	if repo, ok := s.repo.(interface {
		InstanceCredentials(context.Context, string) (InstanceCredentials, error)
		DiagnosticTaskPassword(context.Context, Task) (string, error)
	}); ok {
		if creds, err := repo.InstanceCredentials(ctx, t.InstanceID); err == nil {
			secrets = append(secrets, creds.PanelPassword, creds.SystemPassword)
		}
		password, err := repo.DiagnosticTaskPassword(ctx, t)
		if err != nil {
			return ""
		}
		secrets = append(secrets, password)
	}
	return NodeResponseMessage(message, secrets...)
}
