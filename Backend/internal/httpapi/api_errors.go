package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"openqz/domain"
)

// Keep error as a string for existing panel clients. Consumers can branch on
// code without relying on translated messages or guessing from HTTP status.
func apiFailure(c *gin.Context, status int, code, message string) {
	c.Header("Cache-Control", "no-store")
	c.AbortWithStatusJSON(status, gin.H{"code": code, "error": message})
}

type errorMapping struct {
	cause  error
	status int
	code   string
}

// A host reply can cross the controller wire as a diagnostic string only.
// Match known diagnostics exactly after localization, never arbitrary err.Error().
var controllerErrors = []errorMapping{
	{domain.ErrHostOffline, 503, "HOST_OFFLINE"},
	{domain.ErrHostTimeout, 504, "HOST_TIMEOUT"},
	{domain.ErrHostLimit, 429, "HOST_LIMIT"},
	{domain.ErrGuestOffline, 502, "GUEST_OFFLINE"},
	{domain.ErrGuestRestarting, 409, "GUEST_RESTARTING"},
	{domain.ErrGuestUnsupported, 502, "GUEST_UNSUPPORTED"},
	{domain.ErrGuestAccess, 403, "GUEST_ACCESS_DENIED"},
	{domain.ErrGuestChanged, 409, "GUEST_CHANGED"},
	{domain.ErrGuestTerminal, 502, "GUEST_TERMINAL_UNAVAILABLE"},
	{domain.ErrGuestBindingMismatch, 409, "GUEST_BINDING_MISMATCH"},
	{domain.ErrTerminalSession, 409, "TERMINAL_SESSION_EXPIRED"},
	{domain.ErrTerminalLimit, 429, "TERMINAL_LIMIT"},
	{domain.ErrTerminalInput, 400, "TERMINAL_INPUT_INVALID"},
	{domain.ErrTerminalSize, 400, "TERMINAL_SIZE_INVALID"},
	{domain.ErrTerminalStream, 502, "TERMINAL_STREAM_INTERRUPTED"},
}

var requestErrors = []errorMapping{
	{domain.ErrPairInvalid, 400, "PAIR_INVALID"},
	{domain.ErrPairPending, 409, "PAIR_PENDING"},
	{domain.ErrPairExpired, 404, "PAIR_EXPIRED"},
	{domain.ErrHostMissing, 404, "HOST_RECORD_NOT_FOUND"},
	{domain.ErrHostAuth, 401, "HOST_AUTH_FAILED"},
	{domain.ErrRequestConflict, 409, "REQUEST_ID_CONFLICT"},
	{domain.ErrPortOccupied, 409, "PORT_OCCUPIED"},
	{domain.ErrControllerID, 400, "CONTROLLER_BINDING_INVALID"},
	{domain.ErrInvalid, 400, "INVALID_REQUEST"},
	{domain.ErrUnauthorized, 401, "AUTH_FAILED"},
	{domain.ErrForbidden, 403, "FORBIDDEN"},
	{domain.ErrNotFound, 404, "NOT_FOUND"},
	{domain.ErrConflict, 409, "STATE_CONFLICT"},
}

func writeError(c *gin.Context, err error) {
	status, code, message := classifyError(err)
	if status == http.StatusInternalServerError {
		_ = c.Error(err)
	}
	apiFailure(c, status, code, message)
}

func classifyError(err error) (int, string, string) {
	for _, m := range requestErrors {
		if errors.Is(err, m.cause) {
			code := m.code
			var reason interface{ ErrorCode() string }
			if errors.As(err, &reason) {
				code = reason.ErrorCode()
			}
			return m.status, code, domain.Message(err.Error())
		}
	}
	var detail interface{ NodeDiagnostic() string }
	var diagnostic string
	if errors.Is(err, context.DeadlineExceeded) {
		diagnostic = domain.ErrHostTimeout.Error()
	} else if errors.As(err, &detail) {
		text := strings.TrimSpace(detail.NodeDiagnostic())
		diagnostic = domain.Message(text)
		if strings.EqualFold(text, "Too many active requests") {
			diagnostic = domain.ErrHostLimit.Error()
		}
	}
	for _, m := range controllerErrors {
		if errors.Is(err, m.cause) || diagnostic == m.cause.Error() {
			message := m.cause.Error()
			if m.cause == domain.ErrHostOffline {
				message += "，请联系管理员检查宿主机与主控的连接。"
			}
			return m.status, m.code, message
		}
	}
	if diagnostic != "" {
		return http.StatusBadGateway, "NODE_ERROR", diagnostic
	}
	return http.StatusInternalServerError, "INTERNAL_ERROR", domain.ErrService.Error()
}
