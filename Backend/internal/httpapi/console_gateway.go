package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"openqz/internal/master"
)

const consoleTicketLifetime = 30 * time.Second
const consoleRelayLifetime = 60 * time.Second
const maxConsoleTickets = 1024

type consoleTicket struct {
	target    master.ConsoleTunnelTarget
	expiresAt time.Time
}

type consoleTicketStore struct {
	mu      sync.Mutex
	entries map[string]consoleTicket
}

func (s *consoleTicketStore) issue(target master.ConsoleTunnelTarget, now time.Time) (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(random[:])

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]consoleTicket)
	}
	for key, entry := range s.entries {
		if !now.Before(entry.expiresAt) {
			delete(s.entries, key)
		}
	}
	if len(s.entries) >= maxConsoleTickets {
		return "", master.ErrConflict
	}
	s.entries[token] = consoleTicket{target: target, expiresAt: now.Add(consoleTicketLifetime)}
	return token, nil
}

func (s *consoleTicketStore) consume(token string, now time.Time) (master.ConsoleTunnelTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[token]
	delete(s.entries, token)
	if !ok || !now.Before(entry.expiresAt) {
		return master.ConsoleTunnelTarget{}, master.ErrUnauthorized
	}
	return entry.target, nil
}

func (s *Server) issueConsoleSession(c *gin.Context) {
	if strings.TrimSpace(s.config.VNCGatewayURL) == "" {
		apiFailure(c, http.StatusServiceUnavailable, "GATEWAY_UNCONFIGURED", "网页控制台网关尚未配置")
		return
	}
	gateway, err := url.Parse(s.config.VNCGatewayURL)
	if err != nil || gateway.Host == "" || (gateway.Scheme != "https" && gateway.Scheme != "http" && gateway.Scheme != "wss" && gateway.Scheme != "ws") {
		apiFailure(c, http.StatusServiceUnavailable, "GATEWAY_INVALID", "网页控制台网关地址配置无效")
		return
	}
	target, err := s.service.ConsoleTunnelTarget(c.Request.Context(), getPrincipal(c), c.Param("id"))
	if err != nil {
		writeError(c, err)
		return
	}
	ticket, err := s.consoleTickets.issue(target, s.config.Now())
	if err != nil {
		writeError(c, err)
		return
	}
	query := gateway.Query()
	query.Set("ticket", ticket)
	gateway.RawQuery = query.Encode()

	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Referrer-Policy", "no-referrer")
	c.JSON(http.StatusCreated, gin.H{
		"ticket":     ticket,
		"gatewayUrl": gateway.String(),
		"expiresIn":  int(consoleTicketLifetime.Seconds()),
	})
}

func (s *Server) redeemConsoleSession(c *gin.Context) {
	expected := strings.TrimSpace(s.config.VNCGatewaySecret)
	provided := strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer "))
	if expected == "" || len(expected) != len(provided) || subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) != 1 {
		apiFailure(c, http.StatusUnauthorized, "GATEWAY_AUTH_FAILED", "网关凭证无效")
		return
	}
	if s.config.HostHub == nil {
		apiFailure(c, http.StatusServiceUnavailable, "CONTROLLER_UNAVAILABLE", "控制器连接尚未就绪")
		return
	}
	target, err := s.consoleTickets.consume(c.Param("ticket"), s.config.Now())
	if err != nil {
		writeError(c, err)
		return
	}
	listenAddress := strings.TrimSpace(s.config.VNCRelayListenAddress)
	if listenAddress == "" {
		listenAddress = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		writeError(c, fmt.Errorf("控制台中继监听失败：%w", err))
		return
	}
	tcpListener, ok := listener.(*net.TCPListener)
	if !ok {
		_ = listener.Close()
		writeError(c, errors.New("控制台中继需要 TCP 监听器"))
		return
	}
	_ = tcpListener.SetDeadline(time.Now().Add(consoleRelayLifetime))
	go s.bridgeConsoleOnce(target.HostID, tcpListener)

	advertiseHost := strings.TrimSpace(s.config.VNCRelayAdvertiseHost)
	if advertiseHost == "" {
		advertiseHost = "127.0.0.1"
	}
	port := tcpListener.Addr().(*net.TCPAddr).Port
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"hostname": advertiseHost,
		"port":     port,
		"vmGuid":   target.VMID,
	})
}

func (s *Server) bridgeConsoleOnce(hostID int64, listener *net.TCPListener) {
	defer listener.Close()
	conn, err := listener.Accept()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), consoleRelayLifetime)
	defer cancel()
	_ = s.config.HostHub.BridgeVMConnect(ctx, hostID, conn)
}
