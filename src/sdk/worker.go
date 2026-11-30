package sdk

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Serve runs a provider on the host's bounded stdio transport.
func Serve(ctx context.Context, id, version string, register func(*mcp.Server)) error {
	server := mcp.NewServer(&mcp.Implementation{Name: id, Version: version}, nil)
	register(server)
	return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: FrameLimit})
}
