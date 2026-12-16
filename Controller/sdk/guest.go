package sdk

import (
	"context"

	hostv1 "openqz/controller/sdk/host/v1"
)

// Guest calls the host's GuestService using the current invocation's grant.
// The controller supplies the instance and actions before invoking the plugin.
func (a *App) Guest(ctx context.Context, req hostv1.GuestInvocation, out any) error {
	return remote(ctx, "guest", req, out)
}

// GuestFunctions is the typed client for the built-in guest-service.v1
// contract. Pass the current plugin handler context to every call; retain
// only the returned handles between invocations.
type GuestFunctions struct{ app *App }

func (a *App) GuestService() GuestFunctions { return GuestFunctions{app: a} }

// PiAgent exposes the pigo CLI through the current guest-service grant. The
// executable and its model configuration are managed inside the guest.
type PiAgent struct{ guest GuestFunctions }

func (a *App) PiAgent() PiAgent { return PiAgent{guest: a.GuestService()} }

func (p PiAgent) Start(ctx context.Context, prompt, workingDirectory string) (hostv1.GuestProcess, error) {
	return p.guest.Run(ctx, hostv1.GuestCommand{
		Mode:       hostv1.GuestExecAsync,
		Program:    "pigo",
		Args:       []string{"-p", prompt, "--output-format", "stream-json"},
		WorkingDir: workingDirectory,
	}, nil)
}

func (p PiAgent) Status(ctx context.Context, processID string) (hostv1.GuestProcess, error) {
	return p.guest.GetProcess(ctx, processID)
}

func (p PiAgent) Read(ctx context.Context, processID, cursor string) (hostv1.GuestOutputBatch, error) {
	return p.guest.ReadOutput(ctx, processID, cursor)
}

func (p PiAgent) Cancel(ctx context.Context, processID string) (hostv1.GuestProcess, error) {
	return p.guest.CancelProcess(ctx, processID)
}

func guestResult[T any](ctx context.Context, client GuestFunctions, req hostv1.GuestInvocation) (T, error) {
	var out T
	err := client.app.Guest(ctx, req, &out)
	return out, err
}

func (g GuestFunctions) GetStatus(ctx context.Context) (hostv1.GuestStatus, error) {
	return guestResult[hostv1.GuestStatus](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestStatusGet})
}

func (g GuestFunctions) ReadStatusEvents(ctx context.Context, page hostv1.Page) (hostv1.GuestStatusPage, error) {
	return guestResult[hostv1.GuestStatusPage](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestStatusEvents, Page: page})
}

func (g GuestFunctions) Run(ctx context.Context, cmd hostv1.GuestCommand, stdin []byte) (hostv1.GuestProcess, error) {
	return guestResult[hostv1.GuestProcess](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestExecRun, Command: &cmd, Stdin: stdin})
}

func (g GuestFunctions) GetProcess(ctx context.Context, id string) (hostv1.GuestProcess, error) {
	return guestResult[hostv1.GuestProcess](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestExecStatus, ProcessID: id})
}

func (g GuestFunctions) ReadOutput(ctx context.Context, id, cursor string) (hostv1.GuestOutputBatch, error) {
	return guestResult[hostv1.GuestOutputBatch](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestExecOutput, ProcessID: id, Page: hostv1.Page{Cursor: cursor}})
}

func (g GuestFunctions) CancelProcess(ctx context.Context, id string) (hostv1.GuestProcess, error) {
	return guestResult[hostv1.GuestProcess](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestExecCancel, ProcessID: id})
}

func (g GuestFunctions) ListProcesses(ctx context.Context, page hostv1.Page) (hostv1.ResultPage[hostv1.GuestProcess], error) {
	return guestResult[hostv1.ResultPage[hostv1.GuestProcess]](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestExecList, Page: page})
}

func (g GuestFunctions) OpenTerminal(ctx context.Context, terminal hostv1.GuestTerminalOpen) (hostv1.GuestHandle, error) {
	return guestResult[hostv1.GuestHandle](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestTerminalOpenOp, Terminal: &terminal})
}

func (g GuestFunctions) ReadTerminal(ctx context.Context, h hostv1.GuestHandle) (hostv1.GuestChunk, error) {
	return guestResult[hostv1.GuestChunk](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestTerminalRead, Handle: h.ID})
}

func (g GuestFunctions) WriteTerminal(ctx context.Context, h hostv1.GuestHandle, data []byte) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestTerminalWrite, Handle: h.ID, Data: data}, nil)
}

func (g GuestFunctions) ResizeTerminal(ctx context.Context, h hostv1.GuestHandle, size hostv1.GuestTerminalSize) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestTerminalResize, Handle: h.ID, Size: &size}, nil)
}

func (g GuestFunctions) CloseTerminal(ctx context.Context, h hostv1.GuestHandle) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestTerminalClose, Handle: h.ID}, nil)
}

func (g GuestFunctions) OpenUpload(ctx context.Context, transfer hostv1.GuestFileTransfer) (hostv1.GuestFileHandle, error) {
	return guestResult[hostv1.GuestFileHandle](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestUploadOpen, Transfer: &transfer})
}

func (g GuestFunctions) WriteUpload(ctx context.Context, h hostv1.GuestHandle, offset uint64, data []byte) (hostv1.GuestFileTransfer, error) {
	return guestResult[hostv1.GuestFileTransfer](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestUploadWrite, Handle: h.ID, Offset: offset, Data: data})
}

func (g GuestFunctions) CommitUpload(ctx context.Context, h hostv1.GuestHandle) (hostv1.GuestFileTransfer, error) {
	return guestResult[hostv1.GuestFileTransfer](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestUploadCommit, Handle: h.ID})
}

func (g GuestFunctions) UploadStatus(ctx context.Context, id string) (hostv1.GuestFileTransfer, error) {
	return guestResult[hostv1.GuestFileTransfer](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestUploadStatus, TransferID: id})
}

func (g GuestFunctions) CloseUpload(ctx context.Context, h hostv1.GuestHandle) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestUploadClose, Handle: h.ID}, nil)
}

func (g GuestFunctions) OpenDownload(ctx context.Context, transfer hostv1.GuestFileTransfer) (hostv1.GuestFileHandle, error) {
	return guestResult[hostv1.GuestFileHandle](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestDownloadOpen, Transfer: &transfer})
}

func (g GuestFunctions) ReadDownload(ctx context.Context, h hostv1.GuestHandle, offset uint64) (hostv1.GuestChunk, error) {
	return guestResult[hostv1.GuestChunk](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestDownloadRead, Handle: h.ID, Offset: offset})
}

func (g GuestFunctions) CloseDownload(ctx context.Context, h hostv1.GuestHandle) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestDownloadClose, Handle: h.ID}, nil)
}

func (g GuestFunctions) StatFile(ctx context.Context, path string) (hostv1.GuestFileInfo, error) {
	return guestResult[hostv1.GuestFileInfo](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestFileStat, Path: path})
}

func (g GuestFunctions) ListFiles(ctx context.Context, path string, page hostv1.Page) (hostv1.ResultPage[hostv1.GuestFileInfo], error) {
	return guestResult[hostv1.ResultPage[hostv1.GuestFileInfo]](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestFileList, Path: path, Page: page})
}

func (g GuestFunctions) ChangeFile(ctx context.Context, change hostv1.GuestFileChange) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestFileEdit, Change: &change}, nil)
}

func (g GuestFunctions) ChecksumFile(ctx context.Context, path string) (string, error) {
	return guestResult[string](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestFileHash, Path: path})
}

func (g GuestFunctions) RestartAgent(ctx context.Context) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestAgentRestart}, nil)
}

func (g GuestFunctions) UpdateAgent(ctx context.Context, release hostv1.GuestRelease) (hostv1.GuestReleaseStatus, error) {
	return guestResult[hostv1.GuestReleaseStatus](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestAgentUpdate, Release: &release})
}

func (g GuestFunctions) GetUpdateStatus(ctx context.Context, id string) (hostv1.GuestReleaseStatus, error) {
	return guestResult[hostv1.GuestReleaseStatus](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestAgentUpdateStatus, ReleaseID: id})
}

func (g GuestFunctions) OpenForward(ctx context.Context, guestPort uint16) (hostv1.GuestForward, error) {
	return guestResult[hostv1.GuestForward](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestRescueOpen, GuestPort: guestPort})
}

func (g GuestFunctions) GetForward(ctx context.Context, h hostv1.GuestHandle) (hostv1.GuestForward, error) {
	return guestResult[hostv1.GuestForward](ctx, g, hostv1.GuestInvocation{Operation: hostv1.GuestRescueStatus, Handle: h.ID})
}

func (g GuestFunctions) CloseForward(ctx context.Context, h hostv1.GuestHandle) error {
	return g.app.Guest(ctx, hostv1.GuestInvocation{Operation: hostv1.GuestRescueClose, Handle: h.ID}, nil)
}
