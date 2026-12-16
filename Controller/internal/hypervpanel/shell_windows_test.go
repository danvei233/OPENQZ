//go:build windows

package hypervpanel

import (
	"strings"
	"testing"
	"time"
)

func TestShellSessionReadsInputAndCloses(t *testing.T) {
	manager := &shellManager{}
	id, err := manager.start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.closeAll)

	session, err := manager.lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	var transcript strings.Builder
	sent := false
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		output, closed := session.read()
		transcript.Write(output)
		if strings.Contains(string(output), "\x1b[6n") {
			session.write("\x1b[1;1R")
		}
		if !sent && strings.Contains(transcript.String(), "PS ") {
			sent = true
			session.write("Write-Output ('OPENQZ_'+'SHELL_SESSION_TEST')\r")
		}
		if strings.Contains(transcript.String(), "OPENQZ_SHELL_SESSION_TEST") {
			manager.close(id)
			deadline = time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				_, closed := session.read()
				if closed {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatal("Shell session did not report closed after termination")
		}
		if closed {
			t.Fatalf("Shell process exited before returning output: %q", output)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("Shell session did not return PowerShell output: %q", transcript.String())
}
