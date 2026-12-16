package hostv1

import (
	"context"
	"io"
	"time"
)

type GuestTransport string

const (
	GuestVSock    GuestTransport = "vsock"
	GuestHVSocket GuestTransport = "hvsock"
)

type GuestConnectionState string

const (
	GuestNotConfigured GuestConnectionState = "not_configured"
	GuestConnecting    GuestConnectionState = "connecting"
	GuestOnline        GuestConnectionState = "online"
	GuestOffline       GuestConnectionState = "offline"
	GuestIncompatible  GuestConnectionState = "incompatible"
	GuestTrustFailed   GuestConnectionState = "trust_failed"
	GuestUpdating      GuestConnectionState = "updating"
)

type GuestEnvironment struct {
	AgentVersion    string         `json:"agentVersion"`
	ProtocolVersion uint32         `json:"protocolVersion"`
	OS              string         `json:"os"`
	Distribution    string         `json:"distribution,omitempty"`
	OSVersion       string         `json:"osVersion"`
	Arch            string         `json:"arch"`
	Hostname        string         `json:"hostname"`
	Hypervisor      string         `json:"hypervisor,omitempty"` // diagnostic only
	Transport       GuestTransport `json:"transport"`
	Privilege       string         `json:"privilege"`
	Shells          []string       `json:"shells,omitempty"`
	Capabilities    []string       `json:"capabilities"`
}

type GuestStatus struct {
	Instance    InstanceKey          `json:"instance"`
	State       GuestConnectionState `json:"state"`
	ReasonCode  string               `json:"reasonCode,omitempty"`
	Generation  uint64               `json:"generation"`
	LastSeenAt  *time.Time           `json:"lastSeenAt,omitempty"`
	ObservedAt  time.Time            `json:"observedAt"`
	Environment *GuestEnvironment    `json:"environment,omitempty"`
}

// GuestScope comes from the controller's authorization layer. Its principal,
// plugin identity, actions and expiry are resolved from the opaque grant.
// Implementations must check the instance, peer and allowed action on use.
type GuestScope struct {
	Instance InstanceKey
	Grant    string
}

type GuestStatusPage struct {
	Status     []GuestStatus `json:"status"`
	NextCursor string        `json:"nextCursor"`
	Reset      bool          `json:"reset"`
}

// GuestStatusReader is the read-only portion of the host capability.
// ReadStatusEvents returns the current state on an empty or expired cursor
// (Reset=true), otherwise it returns transitions after that cursor.
type GuestStatusReader interface {
	GetStatus(context.Context, GuestScope) (GuestStatus, error)
	ReadStatusEvents(context.Context, GuestScope, Page) (GuestStatusPage, error)
}

type GuestExecMode string

const (
	GuestExecSync   GuestExecMode = "sync"
	GuestExecAsync  GuestExecMode = "async"
	GuestExecStream GuestExecMode = "stream"
)

// GuestCommand selects a program/argv or a shell and script, never both.
// Secret input travels in the scoped stdin stream rather than argv or env.
type GuestCommand struct {
	RequestID  string
	Mode       GuestExecMode
	Program    string
	Args       []string
	Shell      string
	Script     string
	WorkingDir string
	Env        map[string]string
	Timeout    time.Duration
}

type GuestProcess struct {
	ID          string
	RequestID   string
	State       string
	ExitCode    *int
	StartedAt   *time.Time
	CompletedAt *time.Time
	Error       string
}

type GuestOutput struct {
	NextCursor string
	Truncated  bool
	Complete   bool
}

type GuestTerminalSize struct {
	Rows uint16
	Cols uint16
}

type GuestTerminalOpen struct {
	Shell string
	Size  GuestTerminalSize
}

type GuestTerminal interface {
	io.ReadWriteCloser
	Resize(context.Context, GuestTerminalSize) error
}

type GuestFileTransfer struct {
	ID        string
	Path      string
	Size      uint64
	Offset    uint64
	Digest    string
	Published bool
}

type GuestFileInfo struct {
	Path       string
	Kind       string
	Size       uint64
	ModifiedAt time.Time
}

type GuestFileAction string

const (
	GuestFileMkdir  GuestFileAction = "mkdir"
	GuestFileRemove GuestFileAction = "remove"
	GuestFileRename GuestFileAction = "rename"
	GuestFileChmod  GuestFileAction = "chmod"
)

type GuestFileChange struct {
	Action      GuestFileAction
	Path        string
	Destination string
	Mode        *uint32
}

const (
	GuestStatusGet         = "getStatus"
	GuestStatusEvents      = "readStatusEvents"
	GuestExecRun           = "exec.run"
	GuestExecStatus        = "exec.status"
	GuestExecOutput        = "exec.output"
	GuestExecCancel        = "exec.cancel"
	GuestExecList          = "exec.list"
	GuestTerminalAccess    = "terminal"
	GuestTerminalOpenOp    = "terminal.open"
	GuestTerminalRead      = "terminal.output"
	GuestTerminalWrite     = "terminal.write"
	GuestTerminalResize    = "terminal.resize"
	GuestTerminalClose     = "terminal.close"
	GuestUploadAccess      = "file.upload"
	GuestUploadOpen        = "file.upload.open"
	GuestUploadWrite       = "file.upload.write"
	GuestUploadCommit      = "file.upload.commit"
	GuestUploadStatus      = "file.upload.status"
	GuestUploadClose       = "file.upload.close"
	GuestDownloadAccess    = "file.download"
	GuestDownloadOpen      = "file.download.open"
	GuestDownloadRead      = "file.download.read"
	GuestDownloadClose     = "file.download.close"
	GuestFileStat          = "file.stat"
	GuestFileList          = "file.list"
	GuestFileEdit          = "file.change"
	GuestFileHash          = "file.checksum"
	GuestAgentRestart      = "agent.restart"
	GuestAgentUpdate       = "agent.update"
	GuestAgentUpdateStatus = "agent.update.status"
	GuestRescueAccess      = "rescue.forward"
	GuestRescueOpen        = "rescue.open"
	GuestRescueStatus      = "rescue.status"
	GuestRescueClose       = "rescue.close"

	GuestChunkBytes = 16 << 10
)

// GuestInvocation is one bounded plugin callback. The host supplies the
// instance and authorization separately.
type GuestInvocation struct {
	Operation  string             `json:"operation"`
	Command    *GuestCommand      `json:"command,omitempty"`
	Stdin      []byte             `json:"stdin,omitempty"`
	ProcessID  string             `json:"processId,omitempty"`
	Page       Page               `json:"page,omitempty"`
	Path       string             `json:"path,omitempty"`
	Change     *GuestFileChange   `json:"change,omitempty"`
	Handle     string             `json:"handle,omitempty"`
	Terminal   *GuestTerminalOpen `json:"terminal,omitempty"`
	Size       *GuestTerminalSize `json:"size,omitempty"`
	Transfer   *GuestFileTransfer `json:"transfer,omitempty"`
	TransferID string             `json:"transferId,omitempty"`
	Offset     uint64             `json:"offset,omitempty"`
	Data       []byte             `json:"data,omitempty"`
	Release    *GuestRelease      `json:"release,omitempty"`
	ReleaseID  string             `json:"releaseId,omitempty"`
	GuestPort  uint16             `json:"guestPort,omitempty"`
}

type GuestHandle struct {
	ID string `json:"id"`
}

type GuestFileHandle struct {
	GuestHandle
	Transfer GuestFileTransfer `json:"transfer"`
}

// GuestChunk is binary output. A terminal may temporarily return no data
// with EOF=false; a file chunk carries its starting offset.
type GuestChunk struct {
	Data   []byte `json:"data,omitempty"`
	Offset uint64 `json:"offset,omitempty"`
	EOF    bool   `json:"eof"`
}

type GuestForward struct {
	GuestHandle
	GuestPort uint16 `json:"guestPort"`
	HostPort  uint16 `json:"hostPort,omitempty"`
	Address   string `json:"address,omitempty"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
}

type GuestOutputBatch struct {
	GuestOutput
	Stdout []byte `json:"stdout,omitempty"`
	Stderr []byte `json:"stderr,omitempty"`
}

// GuestService is the in-process capability. The SDK exposes the same
// primitives to plugins using opaque handles and bounded chunks.
type GuestService interface {
	GuestStatusReader
	Run(context.Context, GuestScope, GuestCommand, io.Reader) (GuestProcess, error)
	GetProcess(context.Context, GuestScope, string) (GuestProcess, error)
	ReadOutput(context.Context, GuestScope, string, string, io.Writer, io.Writer) (GuestOutput, error)
	CancelProcess(context.Context, GuestScope, string) (GuestProcess, error)
	ListProcesses(context.Context, GuestScope, Page) (ResultPage[GuestProcess], error)
	OpenTerminal(context.Context, GuestScope, GuestTerminalOpen) (GuestTerminal, error)
	Upload(context.Context, GuestScope, GuestFileTransfer, io.Reader) (GuestFileTransfer, error)
	UploadStatus(context.Context, GuestScope, string) (GuestFileTransfer, error)
	Download(context.Context, GuestScope, GuestFileTransfer, io.Writer) (GuestFileTransfer, error)
	StatFile(context.Context, GuestScope, string) (GuestFileInfo, error)
	ListFiles(context.Context, GuestScope, string, Page) (ResultPage[GuestFileInfo], error)
	ChangeFile(context.Context, GuestScope, GuestFileChange) error
	ChecksumFile(context.Context, GuestScope, string) (string, error)
}

type GuestRelease struct {
	Artifact  string
	Manifest  []byte
	Signature []byte
}

type GuestReleaseStatus struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
}

// GuestMaintenance requires explicit host authorization for each operation.
type GuestMaintenance interface {
	UpdateAgent(context.Context, GuestScope, GuestRelease) (GuestReleaseStatus, error)
	GetUpdateStatus(context.Context, GuestScope, string) (GuestReleaseStatus, error)
	RestartAgent(context.Context, GuestScope) error
}
