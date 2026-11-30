package automation

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type FileClipboardAction string

const (
	ClipboardCopy  FileClipboardAction = "copy"
	ClipboardCut   FileClipboardAction = "cut"
	ClipboardPaste FileClipboardAction = "paste"
)

type FileClipboardRequest struct {
	Action         FileClipboardAction `json:"action" jsonschema:"copy, cut, or paste"`
	SourceID       int64               `json:"sourceId,omitempty" jsonschema:"indexed asset ID for copy or cut, from list_assets"`
	SourceRevision string              `json:"sourceRevision,omitempty" jsonschema:"asset revision for copy or cut, from list_assets"`
}

type FileClipboardResult struct {
	State string `json:"state" jsonschema:"ready after copy or cut; queued after paste"`
}

func registerFileClipboard(server *mcp.Server, session *library.Session, generation string,
	authorize func(context.Context) error, options Options) {
	tool := &mcp.Tool{Name: "file_clipboard", Description: "Copy or cut one indexed asset in the granted workspace, or queue paste into its focused local Files pane. Resolve conflicts in the desktop."}
	mcp.AddTool(server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, request FileClipboardRequest) (*mcp.CallToolResult, FileClipboardResult, error) {
		if err := authorize(ctx); err != nil {
			return nil, FileClipboardResult{}, err
		}
		var entry library.Entry
		state := "ready"
		switch request.Action {
		case ClipboardCopy, ClipboardCut:
			if session.Catalog == nil || request.SourceID <= 0 || request.SourceRevision == "" {
				return nil, FileClipboardResult{}, errors.New("copy or cut requires an indexed asset ID and revision")
			}
			var err error
			entry, err = session.Catalog.Find(ctx, request.SourceID)
			if err != nil {
				return nil, FileClipboardResult{}, err
			}
			if request.SourceRevision != revisionOf(entry) {
				return nil, FileClipboardResult{}, errors.New("the asset revision changed; list assets again")
			}
		case ClipboardPaste:
			if request.SourceID != 0 || request.SourceRevision != "" {
				return nil, FileClipboardResult{}, errors.New("paste uses the staged clipboard item")
			}
			state = "queued"
		default:
			return nil, FileClipboardResult{}, errors.New("select copy, cut, or paste")
		}
		if err := options.FileClipboard(ctx, generation, request.Action, entry); err != nil {
			return nil, FileClipboardResult{}, err
		}
		return nil, FileClipboardResult{State: state}, nil
	})
}
