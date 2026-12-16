//go:build linux || windows

package operations

import (
	"bytes"
	"runtime"
	"testing"
	"time"

	guestv1 "openqz/guest-protocol/v1"
)

func TestManagedProcessAndScope(t *testing.T) {
	h := New(t.Context(), Options{Exec: true})
	defer h.Close()
	script := `read -r x; printf 'input:%s' "$x"; printf 'stderr' >&2; exit 7`
	if runtime.GOOS == "windows" {
		script = `$x=[Console]::ReadLine(); [Console]::Write("input:"+$x); [Console]::Error.Write("stderr"); exit 7`
	}
	scope := bytes.Repeat([]byte{1}, 32)
	call := func(op *guestv1.ExecRequest, owner []byte) *guestv1.Response {
		return h.Handle(t.Context(), &guestv1.Request{RequestId: "test", OperationScope: owner, Operation: &guestv1.Request_Exec{Exec: op}})
	}
	run := &guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Run{Run: &guestv1.ExecRun{
		Mode: guestv1.ExecRun_MODE_SYNC, HasStdin: true,
		Command: &guestv1.ExecRun_Shell{Shell: &guestv1.Shell{Script: script}},
	}}}
	first := call(run, scope)
	if first.GetProcess() == nil {
		t.Fatal(first)
	}
	pid, stream := first.GetProcess().GetProcessId(), first.GetProcess().GetStreamId()
	if got := call(run, scope).GetProcess().GetProcessId(); got != pid {
		t.Fatalf("duplicate request started a new process: %s", got)
	}
	status := &guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Status{Status: pid}}
	if got := call(status, bytes.Repeat([]byte{2}, 32)).GetError().GetCode(); got != "not_found" {
		t.Fatalf("cross-scope status: %s", got)
	}
	response := h.Handle(t.Context(), &guestv1.Request{OperationScope: scope, Operation: &guestv1.Request_StreamInput{StreamInput: &guestv1.StreamData{
		StreamId: stream, Kind: guestv1.StreamData_KIND_STDIN, Data: []byte("guest-test\n"), EndOfStream: true,
	}}})
	if response.GetOk() == nil {
		t.Fatal(response)
	}
	await(t, h.tasks[stream].done)
	final := call(status, scope).GetProcess()
	if final.GetState() != "exited" || final.GetExitCode() != 7 {
		t.Fatal(final)
	}
	batch := call(&guestv1.ExecRequest{Operation: &guestv1.ExecRequest_Output{Output: &guestv1.ExecOutput{ProcessId: pid}}}, scope).GetOutput()
	var stdout, stderr bytes.Buffer
	for _, chunk := range batch.GetChunks() {
		switch chunk.GetKind() {
		case guestv1.StreamData_KIND_STDOUT:
			stdout.Write(chunk.GetData())
		case guestv1.StreamData_KIND_STDERR:
			stderr.Write(chunk.GetData())
		}
	}
	if !batch.GetComplete() || stdout.String() != "input:guest-test" || stderr.String() != "stderr" {
		t.Fatalf("stdout=%q stderr=%q complete=%v", stdout.String(), stderr.String(), batch.GetComplete())
	}
}

func TestTerminalRoundTripAndCleanup(t *testing.T) {
	h := New(t.Context(), Options{Terminal: true})
	defer h.Close()
	shell := ""
	command := "stty size; printf 'QZ-%s\\n' \"$((1+2))\"\n"
	want := []byte("41 101")
	if runtime.GOOS == "windows" {
		shells := Shells()
		if len(shells) < 2 {
			t.Fatalf("expected Windows cmd shell: %v", shells)
		}
		shell, command, want = shells[1], "set /a 1220+23\r", []byte("1243")
	}
	result := h.openTerminal("terminal-owner", &guestv1.TerminalOpen{Shell: shell, Size: &guestv1.TerminalSize{Rows: 20, Columns: 80}})
	id := result.GetStream().GetStreamId()
	if id == 0 {
		t.Fatal(result)
	}
	term := h.terms[id]
	if err := term.term.resize(41, 101); err != nil {
		t.Fatal(err)
	}
	if err := term.enqueue(&guestv1.StreamData{Data: []byte(command)}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var cursor, output []byte
	for !bytes.Contains(output, want) && time.Now().Before(deadline) {
		batch, err := term.output(cursor)
		if err != nil {
			t.Fatal(err)
		}
		cursor = batch.GetNextCursor()
		for _, c := range batch.GetChunks() {
			output = append(output, c.GetData()...)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !bytes.Contains(output, want) {
		t.Fatalf("terminal output %q", output)
	}
	term.cancel()
	await(t, term.done)
	if state := term.snapshot().GetState(); state != "cancelled" {
		t.Fatalf("terminal state %q", state)
	}
}

func TestStdinEOFAfterProcessExit(t *testing.T) {
	p := newRecord(3, "fast", true)
	p.inputPos, p.status.State = 7, "exited"
	eof := &guestv1.StreamData{Kind: guestv1.StreamData_KIND_STDIN, Offset: 7, EndOfStream: true}
	if err := p.enqueue(eof); err != nil {
		t.Fatalf("EOF after the last acknowledged bytes failed: %v", err)
	}
	eof.Data = []byte("extra")
	if err := p.enqueue(eof); err.GetCode() != "input_closed" {
		t.Fatalf("unacknowledged input appeared successful: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	h := New(t.Context(), Options{Exec: true})
	defer h.Close()
	script := "sleep 60 & wait"
	if runtime.GOOS == "windows" {
		script = "Start-Sleep 60"
	}
	result := h.run("timeout", "test-scope", &guestv1.ExecRun{
		Mode: guestv1.ExecRun_MODE_ASYNC, TimeoutMillis: 250,
		Command: &guestv1.ExecRun_Shell{Shell: &guestv1.Shell{Script: script}},
	})
	id := result.GetProcess().GetStreamId()
	if id == 0 {
		t.Fatal(result)
	}
	await(t, h.tasks[id].done)
	if state := h.tasks[id].snapshot().GetState(); state != "timed_out" {
		t.Fatalf("process state %q", state)
	}
}

func await(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("process cleanup timed out")
	}
}
