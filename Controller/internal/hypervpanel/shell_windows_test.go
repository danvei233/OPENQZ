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
	// A cold PowerShell start on a busy Windows runner can exceed 12 seconds.
	// Give startup its own budget, keeping command and close timeouts strict.
	deadline := time.Now().Add(45 * time.Second)
	cursorQueries := 0
	for time.Now().Before(deadline) {
		output, closed := session.read()
		transcript.Write(output)
		// ConPTY may split a cursor position request across reads.
		for count := strings.Count(transcript.String(), "\x1b[6n"); cursorQueries < count; cursorQueries++ {
			if err := session.write("\x1b[1;1R"); err != nil {
				t.Fatalf("Reply to cursor position request: %v", err)
			}
		}
		if !sent && strings.Contains(transcript.String(), "PS ") {
			if err := session.write("Write-Output ('OPENQZ_'+'SHELL_SESSION_TEST')\r"); err != nil {
				t.Fatalf("Send PowerShell command: %v", err)
			}
			sent = true
			deadline = time.Now().Add(12 * time.Second)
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
	if !sent {
		t.Fatalf("Timed out waiting for PowerShell prompt: %q", transcript.String())
	}
	t.Fatalf("Shell session did not return PowerShell output: %q", transcript.String())
}
