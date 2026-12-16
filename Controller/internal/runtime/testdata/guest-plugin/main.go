// A private integration fixture; all input passes through the real SDK.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"os"

	"openqz/controller/sdk"
	hostv1 "openqz/controller/sdk/host/v1"
)

//go:embed manifest.json
var assets embed.FS

func main() {
	manifest, _ := assets.ReadFile("manifest.json")
	err := sdk.Serve(manifest, func(_ context.Context, app *sdk.App) error {
		g := app.GuestService()
		return app.RegisterFunc("check", func(ctx context.Context, input json.RawMessage) (any, error) {
			var q hostv1.GuestInvocation
			if err := json.Unmarshal(input, &q); err != nil {
				return nil, err
			}
			h := hostv1.GuestHandle{ID: q.Handle}
			switch q.Operation {
			case hostv1.GuestStatusGet:
				return g.GetStatus(ctx)
			case hostv1.GuestExecRun:
				return g.Run(ctx, *q.Command, q.Stdin)
			case hostv1.GuestExecOutput:
				return g.ReadOutput(ctx, q.ProcessID, q.Page.Cursor)
			case hostv1.GuestTerminalOpenOp:
				return g.OpenTerminal(ctx, *q.Terminal)
			case hostv1.GuestTerminalRead:
				return g.ReadTerminal(ctx, h)
			case hostv1.GuestTerminalWrite:
				return nil, g.WriteTerminal(ctx, h, q.Data)
			case hostv1.GuestTerminalResize:
				return nil, g.ResizeTerminal(ctx, h, *q.Size)
			case hostv1.GuestTerminalClose:
				return nil, g.CloseTerminal(ctx, h)
			case hostv1.GuestUploadOpen:
				return g.OpenUpload(ctx, *q.Transfer)
			case hostv1.GuestUploadWrite:
				return g.WriteUpload(ctx, h, q.Offset, q.Data)
			case hostv1.GuestUploadCommit:
				return g.CommitUpload(ctx, h)
			case hostv1.GuestUploadStatus:
				return g.UploadStatus(ctx, q.TransferID)
			case hostv1.GuestUploadClose:
				return nil, g.CloseUpload(ctx, h)
			case hostv1.GuestDownloadOpen:
				return g.OpenDownload(ctx, *q.Transfer)
			case hostv1.GuestDownloadRead:
				return g.ReadDownload(ctx, h, q.Offset)
			case hostv1.GuestDownloadClose:
				return nil, g.CloseDownload(ctx, h)
			case hostv1.GuestFileEdit:
				return nil, g.ChangeFile(ctx, *q.Change)
			case hostv1.GuestRescueOpen:
				return g.OpenForward(ctx, q.GuestPort)
			case hostv1.GuestRescueStatus:
				return g.GetForward(ctx, h)
			case hostv1.GuestRescueClose:
				return nil, g.CloseForward(ctx, h)
			}
			return nil, fmt.Errorf("invalid integration step")
		})
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
