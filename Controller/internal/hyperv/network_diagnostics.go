package hyperv

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"openqz/domain"
)

type connectivityResult struct {
	Target      string `json:"target"`
	Port        uint16 `json:"port,omitempty"`
	Reachable   bool   `json:"reachable"`
	ElapsedMS   int64  `json:"elapsedMs"`
	RawResponse string `json:"rawResponse,omitempty"`
}

func (s *Service) connectivityCheck(ctx context.Context, action string, raw json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Target    string `json:"target"`
		Port      uint16 `json:"port"`
		TimeoutMS int    `json:"timeoutMs"`
	}
	if err := paramsInto(raw, &input); err != nil {
		return nil, err
	}
	input.Target = strings.TrimSpace(input.Target)
	if err := validateProbeTarget(input.Target); err != nil {
		return nil, err
	}
	if input.TimeoutMS <= 0 {
		input.TimeoutMS = 3000
	}
	if input.TimeoutMS > 30000 {
		return nil, domain.ErrProbeTimeout
	}
	timeout := time.Duration(input.TimeoutMS) * time.Millisecond
	started := time.Now()
	result := connectivityResult{Target: input.Target}

	if action == "network.tcp-ping" {
		if input.Port == 0 {
			return nil, domain.ErrProbePort
		}
		result.Port = input.Port
		dialer := net.Dialer{Timeout: timeout}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(input.Target, strconv.Itoa(int(input.Port))))
		if err != nil {
			result.ElapsedMS = time.Since(started).Milliseconds()
			result.RawResponse = err.Error()
			return json.Marshal(result)
		}
		_ = conn.Close()
		result.Reachable = true
		result.ElapsedMS = time.Since(started).Milliseconds()
		return json.Marshal(result)
	}

	binary, err := exec.LookPath("ping")
	if err != nil {
		return nil, fmt.Errorf("find ping utility: %w", err)
	}
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		command = exec.CommandContext(ctx, binary, "-n", "1", "-w", strconv.Itoa(input.TimeoutMS), input.Target)
	} else {
		seconds := int((timeout + time.Second - 1) / time.Second)
		command = exec.CommandContext(ctx, binary, "-c", "1", "-W", strconv.Itoa(seconds), input.Target)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, runErr := command.Output()
	result.ElapsedMS = time.Since(started).Milliseconds()
	result.Reachable = runErr == nil
	if runErr != nil {
		result.RawResponse = strings.TrimSpace(stderr.String())
		if result.RawResponse == "" {
			result.RawResponse = runErr.Error()
		}
	} else {
		result.RawResponse = strings.TrimSpace(string(out))
	}
	return json.Marshal(result)
}

func validateProbeTarget(target string) error {
	if target == "" || len(target) > 253 || strings.HasPrefix(target, "-") ||
		strings.ContainsAny(target, "\r\n\t /\\\x00") {
		return domain.ErrProbeHost
	}
	if address, err := netip.ParseAddr(target); err == nil {
		if !address.IsValid() || address.IsUnspecified() || address.IsMulticast() {
			return domain.ErrProbeAddress
		}
		return nil
	}
	for _, label := range strings.Split(target, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return domain.ErrProbeHost
		}
		for _, char := range label {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
				char >= '0' && char <= '9' || char == '-') {
				return domain.ErrProbeHost
			}
		}
	}
	return nil
}
