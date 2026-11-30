package mcpcli

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

func Run(ctx context.Context, endpoint, tokenFile, workspaceID string, args []string, output io.Writer) error {
	if tokenFile == "" {
		return errors.New("select a token file with --token-file")
	}
	token, err := os.ReadFile(tokenFile)
	if err != nil {
		return err
	}
	connect := remote.Connect
	if address, err := url.Parse(endpoint); err == nil && address.Scheme == "http" {
		if ip, err := netip.ParseAddr(address.Hostname()); err == nil && ip.IsLoopback() {
			connect = remote.ConnectLocal
		}
	}
	client, _, err := connect(ctx, endpoint, string(token), remote.Identity{})
	if err != nil {
		return err
	}
	defer client.Close()
	var workspace remote.Workspace
	if workspaceID != "" {
		workspace, err = client.OpenWorkspace(ctx, workspaceID)
		if err != nil {
			return err
		}
	}
	runner := &Runner{Resolve: func(context.Context) (Target, error) {
		return Target{Client: client, Workspace: workspace}, nil
	}}
	defer runner.Close()
	return runner.Execute(ctx, strings.Join(args, " "), output)
}
