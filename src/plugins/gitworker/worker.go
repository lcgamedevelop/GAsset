package gitworker

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func Run(ctx context.Context) error {
	server := mcp.NewServer(&mcp.Implementation{Name: "git", Version: "1.4.0"}, nil)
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
	mcp.AddTool(server, &mcp.Tool{Name: "svn_inspect", Description: "Verify the identity of a mounted SVN working copy."}, inspectSVN)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_status", Description: "Read SVN status or the changed paths of a revision."}, svnStatus)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_scopes", Description: "List available SVN repository locations."}, svnScopes)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_history", Description: "Page through SVN revisions for one location."}, svnHistory)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_diff", Description: "Compare SVN content and properties."}, svnDiff)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_prepare_commit", Description: "Review exact SVN working-copy targets."}, svnPrepareCommit)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_commit", Description: "Publish the reviewed SVN targets to the repository."}, svnCommit)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_add", Description: "Schedule one unversioned SVN path."}, svnAdd)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_update", Description: "Update the SVN working copy."}, svnUpdate)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_switch", Description: "Switch a clean SVN working copy."}, svnSwitch)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_capture_comparison", Description: "Capture both SVN resource revisions."}, svnCaptureComparison)
	mcp.AddTool(server, &mcp.Tool{Name: "svn_read_comparison_asset", Description: "Read an SVN comparison dependency."}, svnReadComparisonAsset)
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: sdk.FrameLimit})
}
