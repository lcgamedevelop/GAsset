package builtin

import (
	"github.com/lcgamedevelop/GAsset/src/framework/comparison"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/artboard"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/diagramview"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/unityproject"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RegisterWorkspaceTools connects the built-in contributions to a workspace grant.
func RegisterWorkspaceTools(server *mcp.Server, session *library.Session, files *library.Files,
	providers *plugins.Host, writes bool) func() {
	return registerWorkspaceTools(server, session, files, providers, writes, comparison.Service{})
}

// WorkspaceTools binds rendering-backed commands to the shared host renderer.
func WorkspaceTools(renderer *rendering.Renderer, compilers documents.Compilers) func(*mcp.Server, *library.Session, *library.Files, *plugins.Host, bool) func() {
	comparing := comparison.Service{Renderer: renderer, Compilers: compilers}
	return func(server *mcp.Server, session *library.Session, files *library.Files, providers *plugins.Host, writes bool) func() {
		return registerWorkspaceTools(server, session, files, providers, writes, comparing)
	}
}

func registerWorkspaceTools(server *mcp.Server, session *library.Session, files *library.Files,
	providers *plugins.Host, writes bool, comparing comparison.Service) func() {
	refreshArtboard := artboard.RegisterTools(server, session, files, providers, writes)
	diagramOptions := diagramview.ToolOptions{Renderer: comparing.Renderer}
	if writes {
		diagramOptions.Files = files
	}
	refreshDiagram := diagramview.RegisterTools(server, session, providers, diagramOptions)
	refreshGit := gitproject.RegisterTools(server, session, files, providers, writes, comparing)
	refreshUnity := unityproject.RegisterTools(server, session, providers, writes)
	return func() {
		refreshArtboard()
		refreshDiagram()
		refreshGit()
		refreshUnity()
	}
}
