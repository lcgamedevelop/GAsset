package automation

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type ThumbnailRequest = thumbnails.ToolRequest
type ThumbnailResult = thumbnails.ToolResult
type ArtifactRequest = thumbnails.ChunkRequest
type ArtifactChunk = thumbnails.ChunkResult

const thumbnailTicketIdle = 30 * time.Second

type thumbnailTicket struct {
	artifact  thumbnails.Artifact
	entry     library.Entry
	result    ThumbnailResult
	expires   time.Time
	timer     *time.Timer
	cancel    context.CancelFunc
	unreserve func()
}

type thumbnailRoutes struct {
	session *library.Session
	service *thumbnails.Service
	ctx     context.Context
	access  thumbnails.Access
	mu      sync.Mutex
	tickets map[string]*thumbnailTicket
	close   context.CancelFunc
}

func registerThumbnails(server *mcp.Server, session *library.Session, options Options, identity *remoteIdentity) func() {
	if options.Thumbnails == nil || session.Catalog == nil {
		return func() {}
	}
	ctx, stop := context.WithCancel(session.Context)
	routes := &thumbnailRoutes{
		session: session, service: options.Thumbnails, ctx: ctx, close: stop,
		access: thumbnails.Access{Binding: rand.Text()}, tickets: make(map[string]*thumbnailTicket),
	}
	if identity != nil {
		routes.access.Owner = identity.taskOwner()
		routes.access.Binding = strings.Join([]string{identity.server, identity.account, identity.grantRevision(),
			identity.startup, identity.workspace, identity.generation}, "\x00")
		routes.access.Permit = func(root, relative string) bool {
			if options.Remote.WorkspaceLimit != "" && options.Remote.WorkspaceLimit != session.Workspace.ID {
				return false
			}
			for element := range strings.SplitSeq(relative, "/") {
				if strings.HasPrefix(element, ".") {
					return false
				}
			}
			return path.Clean(relative) == relative && permitsRemotePath(session.Workspace, options.Remote.StateDirectory, root, relative)
		}
	}
	registerCommonThumbnailSettings(server, options)
	type providerQuery struct {
		Extension string `json:"extension" jsonschema:"file extension with an optional leading dot"`
	}
	type providerResult struct {
		Providers []thumbnails.Provider `json:"providers"`
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "gasset.framework.resource.thumbnail_providers",
		Description: "List active thumbnail providers for a file extension in this workspace.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, query providerQuery) (*mcp.CallToolResult, providerResult, error) {
		if err := ctx.Err(); err != nil {
			return nil, providerResult{}, err
		}
		providers, err := options.Thumbnails.Providers(query.Extension)
		return nil, providerResult{Providers: providers}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "request_thumbnail", Description: "Generate or reuse a thumbnail. Await it directly or request, poll and release an asynchronous ticket."},
		func(ctx context.Context, call *mcp.CallToolRequest, request ThumbnailRequest) (*mcp.CallToolResult, ThumbnailResult, error) {
			if identity != nil && (request.Async || request.Ticket != "" || len(call.Params.Meta) != 0) {
				if code := identity.authorize(ctx, call, true); code != "" {
					return remoteProblem(code), ThumbnailResult{}, nil
				}
			}
			result, err := routes.request(ctx, request)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "read_thumbnail", Description: "Read the exact scoped thumbnail PNG in chunks of up to 64 KiB."},
		func(ctx context.Context, call *mcp.CallToolRequest, request ArtifactRequest) (*mcp.CallToolResult, ArtifactChunk, error) {
			if identity != nil && len(call.Params.Meta) != 0 {
				if code := identity.authorize(ctx, call, true); code != "" {
					return remoteProblem(code), ArtifactChunk{}, nil
				}
			}
			data, end, err := routes.service.ReadBound(ctx, session.Scope(), routes.access.Binding, request.Key, request.Offset, request.Limit)
			return nil, ArtifactChunk{Data: base64.StdEncoding.EncodeToString(data), End: end}, err
		})
	return sync.OnceFunc(func() {
		stop()
		routes.mu.Lock()
		defer routes.mu.Unlock()
		for id := range routes.tickets {
			routes.retire(id)
		}
	})
}

func (r *thumbnailRoutes) request(ctx context.Context, in ThumbnailRequest) (ThumbnailResult, error) {
	if in.Ticket != "" {
		if in.ID != 0 || in.Bounds != 0 || in.Revision != "" || in.KnownPreviewRevision != "" || in.Visible || len(in.Ticket) > 64 {
			return ThumbnailResult{}, errors.New("ticket operations use the already bound source")
		}
		return r.poll(ctx, in.Ticket, in.Release)
	}
	if in.ID < 1 || in.Release || in.Bounds != 128 && in.Bounds != 256 || in.Async && in.Revision == "" ||
		len(in.Revision) > 64 || len(in.KnownPreviewRevision) > 64 {
		return ThumbnailResult{}, errors.New("invalid thumbnail request")
	}
	entry, err := r.session.Catalog.Find(ctx, in.ID)
	if err != nil || !r.permits(entry) {
		return ThumbnailResult{}, errors.New("thumbnail source is outside the granted browse scope")
	}
	if in.Revision != "" && revisionOf(entry) != in.Revision {
		return ThumbnailResult{}, library.ErrSourceRevision
	}
	request := thumbnails.Request{Bounds: in.Bounds, Access: r.access, Visible: in.Visible, Delivery: true,
		KnownRevision: in.KnownPreviewRevision}
	if !in.Async {
		a, err := r.service.Preview(ctx, r.session, entry, request, nil)
		if err != nil {
			return ThumbnailResult{}, err
		}
		if len(a.PNG) == 0 && !a.Unchanged {
			return ThumbnailResult{}, errors.New("asset has no content thumbnail")
		}
		return thumbnailOutcome(a, nil), nil
	}
	return r.start(entry, request)
}

func (r *thumbnailRoutes) permits(entry library.Entry) bool {
	return !entry.Directory && !entry.Symlink &&
		(r.access.Permit == nil || r.access.Permit(entry.RootID, entry.Relative))
}

func (r *thumbnailRoutes) start(entry library.Entry, request thumbnails.Request) (ThumbnailResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return ThumbnailResult{}, err
	}
	unreserve, ok := r.service.TakeTicket()
	if !ok {
		return ThumbnailResult{}, errors.New("thumbnail request limit reached")
	}
	id := rand.Text()
	ctx, cancel := context.WithTimeout(r.ctx, 60*time.Second)
	ticket := &thumbnailTicket{entry: entry, cancel: cancel, unreserve: unreserve,
		result: ThumbnailResult{State: "pending", Phase: thumbnails.Checking, Ticket: id}}
	r.tickets[id] = ticket
	r.renew(id, ticket)
	go func() {
		defer cancel()
		artifact, err := r.service.Preview(ctx, r.session, entry, request, func(phase thumbnails.Phase) {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.tickets[id] == ticket {
				ticket.result.Phase = phase
			}
		})
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.tickets[id] != ticket {
			r.service.ReleaseDelivery(r.session.Scope(), r.access.Binding, artifact.Key)
			return
		}
		ticket.artifact = artifact
		ticket.result = thumbnailOutcome(artifact, err)
		ticket.result.Ticket = id
	}()
	return ticket.result, nil
}

func thumbnailOutcome(artifact thumbnails.Artifact, err error) ThumbnailResult {
	result := ThumbnailResult{Key: artifact.Key, Bytes: len(artifact.PNG), PreviewRevision: artifact.Revision}
	if artifact.Info != (sdk.Inspection{}) {
		result.Info = &artifact.Info
	}
	switch {
	case errors.Is(err, thumbnails.ErrCancelled):
		result.State, result.Reason = "cancelled", err.Error()
	case errors.Is(err, thumbnails.ErrUnavailable):
		result.State, result.Reason = "unavailable", err.Error()
	case err != nil:
		result.State, result.Reason = "failed", err.Error()
	case artifact.Unchanged:
		result.State = "unchanged"
	case artifact.Key != "":
		result.State = "ready"
	default:
		result.State, result.Reason = "unavailable", "asset has no content thumbnail"
	}
	return result
}

func (r *thumbnailRoutes) poll(ctx context.Context, id string, release bool) (ThumbnailResult, error) {
	r.mu.Lock()
	ticket := r.tickets[id]
	var observed thumbnails.Artifact
	if ticket != nil {
		observed = ticket.artifact
	}
	r.mu.Unlock()
	if ticket == nil {
		return ThumbnailResult{}, errors.New("thumbnail request is unavailable in this scope")
	}
	entry, err := r.session.Catalog.Find(ctx, ticket.entry.ID)
	current := err == nil && r.permits(entry) && entry.RootID == ticket.entry.RootID &&
		entry.Relative == ticket.entry.Relative && revisionOf(entry) == revisionOf(ticket.entry)
	current = current && observed.Validate(ctx) == nil
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tickets[id] != ticket {
		return ThumbnailResult{}, errors.New("thumbnail request expired")
	}
	if !current || release || time.Now().After(ticket.expires) {
		r.retire(id)
		if !current {
			return ThumbnailResult{}, library.ErrSourceRevision
		}
		if release {
			return ThumbnailResult{State: "released"}, nil
		}
		return ThumbnailResult{}, errors.New("thumbnail request expired")
	}
	r.renew(id, ticket)
	return ticket.result, nil
}

func (r *thumbnailRoutes) renew(id string, ticket *thumbnailTicket) {
	ticket.expires = time.Now().Add(thumbnailTicketIdle)
	if ticket.timer == nil {
		ticket.timer = time.AfterFunc(thumbnailTicketIdle, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.tickets[id] != ticket {
				return
			}
			if remaining := time.Until(ticket.expires); remaining > 0 {
				ticket.timer.Reset(remaining)
			} else {
				r.retire(id)
			}
		})
	} else {
		ticket.timer.Reset(thumbnailTicketIdle)
	}
}

func (r *thumbnailRoutes) retire(id string) {
	ticket := r.tickets[id]
	delete(r.tickets, id)
	ticket.timer.Stop()
	ticket.cancel()
	ticket.unreserve()
	r.service.ReleaseDelivery(r.session.Scope(), r.access.Binding, ticket.result.Key)
}
