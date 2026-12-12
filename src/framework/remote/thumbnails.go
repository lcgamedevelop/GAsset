package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type PreviewState struct {
	Phase    thumbnails.Phase
	Received int
	Total    int
}

func supportsThumbnailTicket(schema any) bool {
	data, err := json.Marshal(schema)
	if err != nil {
		return false
	}
	var body struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return false
	}
	for _, field := range []string{"async", "revision", "ticket", "release", "known_preview_revision", "visible"} {
		if len(body.Properties[field]) == 0 {
			return false
		}
	}
	return true
}

func (c *Client) ThumbnailCapability(ctx context.Context, workspace Workspace) (bool, error) {
	tools, err := c.Tools(ctx, workspace)
	if err != nil {
		return false, err
	}
	var request, read bool
	for _, tool := range tools {
		switch tool.Name {
		case "request_thumbnail":
			request = supportsThumbnailTicket(tool.InputSchema)
		case "read_thumbnail":
			read = true
		}
	}
	return request && read, nil
}

func (c *Client) Thumbnail(ctx context.Context, workspace Workspace, root Root, entry Entry, visible bool,
	cache *thumbnails.Service, update func(PreviewState)) (thumbnails.Artifact, error) {
	if entry.Kind != "file" || entry.AssetID <= 0 || entry.Revision == "" || !root.Contains(entry.Path) {
		return thumbnails.Artifact{}, thumbnails.ErrUnavailable
	}
	const bounds = 256
	bindingData, err := json.Marshal([]any{c.identity.ServerID, c.identity.AccountID, c.identity.GrantRevision,
		workspace.ID, root.ID, entry.AssetID, entry.Path, entry.Revision, bounds})
	if err != nil {
		return thumbnails.Artifact{}, err
	}
	binding := string(bindingData)
	request := thumbnails.ToolRequest{ID: entry.AssetID, Bounds: bounds, Async: true, Revision: entry.Revision, Visible: visible}
	if cache != nil {
		request.KnownPreviewRevision = cache.DownloadedPreview(ctx, binding)
	}
	result, err := c.fetchThumbnail(ctx, workspace, request, binding, cache, update)
	if errors.Is(err, errPreviewCacheMiss) {
		request.KnownPreviewRevision = ""
		return c.fetchThumbnail(ctx, workspace, request, binding, cache, update)
	}
	return result, err
}

var errPreviewCacheMiss = errors.New("downloaded preview was reclaimed")

func (c *Client) fetchThumbnail(ctx context.Context, workspace Workspace, request thumbnails.ToolRequest, binding string,
	cache *thumbnails.Service, update func(PreviewState)) (thumbnails.Artifact, error) {
	var reply thumbnails.ToolResult
	if err := c.CallTool(ctx, "request_thumbnail", workspace, request, &reply); err != nil {
		return thumbnails.Artifact{}, err
	}
	ticket := reply.Ticket
	if ticket == "" || len(ticket) > 64 {
		return thumbnails.Artifact{}, ErrProtocol
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		var ignored thumbnails.ToolResult
		_ = c.CallTool(release, "request_thumbnail", workspace, thumbnails.ToolRequest{Ticket: ticket, Release: true}, &ignored)
	}()
	const pollInterval = 125 * time.Millisecond
	delay, nextDelay := pollInterval, pollInterval
	if reply.Phase == thumbnails.Checking {
		// Check once for a warm preview before the regular polling interval.
		const cacheCheckDelay = 20 * time.Millisecond
		delay, nextDelay = cacheCheckDelay, pollInterval-cacheCheckDelay
	}
	for reply.State == "pending" {
		if update != nil {
			update(PreviewState{Phase: reply.Phase})
		}
		timer := time.NewTimer(delay)
		delay, nextDelay = nextDelay, pollInterval
		select {
		case <-ctx.Done():
			timer.Stop()
			return thumbnails.Artifact{}, ctx.Err()
		case <-timer.C:
		}
		reply = thumbnails.ToolResult{}
		if err := c.CallTool(ctx, "request_thumbnail", workspace, thumbnails.ToolRequest{Ticket: ticket}, &reply); err != nil {
			return thumbnails.Artifact{}, err
		}
		if reply.Ticket != ticket {
			return thumbnails.Artifact{}, ErrProtocol
		}
	}
	result := thumbnails.Artifact{Revision: reply.PreviewRevision}
	if reply.Info != nil {
		result.Info = *reply.Info
	}
	switch reply.State {
	case "unchanged":
		if cache == nil || result.Revision == "" || result.Revision != request.KnownPreviewRevision {
			return result, ErrProtocol
		}
		pixels, err := cache.ReadDownloaded(ctx, binding, result.Revision)
		if err != nil {
			return result, errPreviewCacheMiss
		}
		result.PNG = pixels
		return result, nil
	case "cancelled":
		return result, thumbnails.ErrCancelled
	case "unavailable":
		return result, fmt.Errorf("%w: %s", thumbnails.ErrUnavailable, reply.Reason)
	case "failed":
		return result, errors.New(reply.Reason)
	case "ready":
		if reply.Bytes < 1 || reply.Bytes > sdk.ThumbnailOutputLimit || reply.Key == "" || result.Revision == "" {
			return result, ErrProtocol
		}
	default:
		return result, ErrProtocol
	}
	pixels, err := c.readThumbnail(ctx, workspace, reply.Key, reply.Bytes, update)
	if err != nil {
		return result, err
	}
	if cache != nil {
		// A cache admission failure still permits the current preview.
		_ = cache.StoreDownloaded(ctx, binding, result.Revision, pixels)
	}
	result.PNG = pixels
	return result, ctx.Err()
}

func (c *Client) readThumbnail(ctx context.Context, workspace Workspace, key string, total int,
	update func(PreviewState)) ([]byte, error) {
	if update != nil {
		update(PreviewState{Phase: thumbnails.Syncing, Total: total})
	}
	var png bytes.Buffer
	png.Grow(total)
	for png.Len() < total {
		want := min(total-png.Len(), 64<<10)
		var chunk thumbnails.ChunkResult
		if err := c.CallTool(ctx, "read_thumbnail", workspace,
			thumbnails.ChunkRequest{Key: key, Offset: png.Len(), Limit: want}, &chunk); err != nil {
			return nil, err
		}
		if len(chunk.Data) > base64.StdEncoding.EncodedLen(want) {
			return nil, ErrProtocol
		}
		data, err := base64.StdEncoding.DecodeString(chunk.Data)
		if err != nil || len(data) != want {
			return nil, ErrProtocol
		}
		png.Write(data)
		if chunk.End != (png.Len() == total) {
			return nil, ErrProtocol
		}
		if update != nil {
			update(PreviewState{Phase: thumbnails.Syncing, Received: png.Len(), Total: total})
		}
	}
	if !thumbnails.ValidPNG(png.Bytes(), 256) {
		return nil, ErrProtocol
	}
	return png.Bytes(), nil
}
