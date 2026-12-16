package hyperv

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
)

//go:embed hyperv.ps1
var script string

type Platform interface {
	Execute(context.Context, string, any) (json.RawMessage, error)
}
type PowerShell struct{}

func (PowerShell) Execute(ctx context.Context, operation string, payload any) (json.RawMessage, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("the Hyper-V provider requires Windows")
	}
	sys, err := exec.LookPath("powershell.exe")
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(sys) {
		return nil, errors.New("PowerShell path is not absolute")
	}
	// Pass the fixed provider script as a separate line, outside the Windows
	// command-line limit. The same reader consumes the buffered JSON request.
	const bootstrap = `[Console]::InputEncoding=[Text.UTF8Encoding]::new($false);$provider=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadLine()));& ([ScriptBlock]::Create($provider))`
	cmd := exec.CommandContext(ctx, sys, "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded(bootstrap))
	cmd.Stdin = io.MultiReader(strings.NewReader(base64.StdEncoding.EncodeToString([]byte(script))+"\n"), bytes.NewReader(marshal(struct {
		Op     string `json:"op"`
		Params any    `json:"params"`
	}{operation, payload})))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("Hyper-V %s: %w: %s", operation, err, strings.TrimSpace(stderr.String()))
	}
	out = bytes.TrimSpace(out)
	if !json.Valid(out) {
		return nil, fmt.Errorf("Hyper-V %s: invalid response", operation)
	}
	return out, nil
}
func encoded(text string) string {
	u := utf16.Encode([]rune(text))
	p := make([]byte, 2*len(u))
	for i, r := range u {
		binary.LittleEndian.PutUint16(p[2*i:], r)
	}
	return base64.StdEncoding.EncodeToString(p)
}
