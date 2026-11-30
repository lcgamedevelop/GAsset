package gitworker

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func Run(ctx context.Context) error {
	server := mcp.NewServer(&mcp.Implementation{Name: "git", Version: "1.2.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "status", Description: "List working tree changes."}, gitStatus)
	mcp.AddTool(server, &mcp.Tool{Name: "history", Description: "Read recent commits."}, gitHistory)
	mcp.AddTool(server, &mcp.Tool{Name: sdk.GitBranchesAction, Description: "Read local and remote-tracking branch references."}, gitBranches)
	mcp.AddTool(server, &mcp.Tool{Name: "diff", Description: "Read the selected file difference."}, gitDiff)
	mcp.AddTool(server, &mcp.Tool{Name: sdk.GitCaptureComparison, Description: "Capture the two selected Git resource versions."}, captureGitComparison)
	mcp.AddTool(server, &mcp.Tool{Name: sdk.GitReadComparisonAsset, Description: "Read an asset from a captured Git revision."}, readGitComparisonAsset)
	mcp.AddTool(server, &mcp.Tool{Name: "stage", Description: "Stage the selected local file."}, gitStage)
	mcp.AddTool(server, &mcp.Tool{Name: "unstage", Description: "Unstage the selected local file."}, gitUnstage)
	mcp.AddTool(server, &mcp.Tool{Name: "prepare_commit", Description: "Read the staged snapshot for commit confirmation."}, gitPrepareCommit)
	mcp.AddTool(server, &mcp.Tool{Name: "commit", Description: "Commit the reviewed local index."}, gitCommit)
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: sdk.FrameLimit})
}
