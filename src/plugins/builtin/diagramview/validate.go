package diagramview

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type validateInput struct {
	Body string `json:"body" jsonschema:"complete standalone Mermaid source of up to 192 KiB"`
}

type validationResult struct {
	Valid       bool                   `json:"valid"`
	Diagnostics []rendering.Diagnostic `json:"diagnostics"`
}

func validateDiagram(ctx context.Context, renderer *rendering.Renderer, kind, body string) (validationResult, error) {
	if body == "" || len(body) > documents.DiagramSourceLimit || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return validationResult{}, errors.New("expected a nonempty UTF-8 Mermaid source of up to 192 KiB")
	}
	diagnostics, err := renderer.ValidateMermaid(ctx, kind, body)
	if err != nil {
		return validationResult{}, err
	}
	return validationResult{Valid: len(diagnostics) == 0, Diagnostics: diagnostics}, nil
}

func registerValidateTool(server *mcp.Server, session *library.Session, prefix, kind string, options ToolOptions, available func() bool) {
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "validate", Description: "Validate the syntax and kind of a standalone Mermaid diagram."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input validateInput) (*mcp.CallToolResult, validationResult, error) {
			withdrawn := errors.New("the diagram provider generation is no longer active")
			if !available() {
				return nil, validationResult{}, withdrawn
			}
			end, err := session.BeginWork()
			if err != nil {
				return nil, validationResult{}, err
			}
			defer end()
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			stop := context.AfterFunc(session.Context, cancel)
			defer stop()
			result, err := validateDiagram(ctx, options.Renderer, kind, input.Body)
			if err == nil && !available() {
				err = withdrawn
			}
			return nil, result, err
		})
}
