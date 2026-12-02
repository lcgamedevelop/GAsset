package automation

import (
	"context"
	"errors"
	"strconv"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type cacheCleanRequest struct {
	EnforceQuota bool `json:"enforce_quota,omitempty" jsonschema:"delete only as needed to enforce the configured workspace quota"`
}

type cacheRebuildRequest struct {
	Types []string `json:"types,omitempty" jsonschema:"cache types to regenerate, defaults to all enabled types"`
}

type configureCacheRequest struct {
	QuotaBytes      string `json:"quota_bytes" jsonschema:"cache quota in bytes as a decimal string"`
	AutoCleanup     bool   `json:"auto_cleanup" jsonschema:"run periodic workspace cache cleanup"`
	IntervalSeconds int    `json:"interval_seconds" jsonschema:"automatic cleanup interval between 30 and 86400 seconds"`
	GeneratedDays   *int   `json:"generated_retention_days,omitempty" jsonschema:"generated preview retention in whole days (1–3650)"`
	DownloadedDays  *int   `json:"downloaded_retention_days,omitempty" jsonschema:"downloaded preview retention in whole days (1–3650)"`
}

type cacheSettingsReply struct {
	QuotaBytes      string `json:"quota_bytes"`
	AutoCleanup     bool   `json:"auto_cleanup"`
	IntervalSeconds int    `json:"cleanup_interval_seconds"`
	GeneratedDays   int    `json:"generated_retention_days"`
	DownloadedDays  int    `json:"downloaded_retention_days"`
}

func cachePolicyReply(policy thumbnails.Policy) cacheSettingsReply {
	return cacheSettingsReply{strconv.FormatInt(policy.QuotaBytes, 10), policy.AutoCleanup, policy.IntervalSeconds, policy.GeneratedRetentionDays, policy.DownloadedRetentionDays}
}

type cacheStatsReply struct {
	LogicalBytes        string                 `json:"logical_bytes"`
	GeneratedBytes      string                 `json:"generated_bytes"`
	DownloadedBytes     string                 `json:"downloaded_bytes"`
	StoredBytes         string                 `json:"stored_bytes"`
	Objects             string                 `json:"objects"`
	Stages              string                 `json:"stages"`
	Leased              string                 `json:"leased"`
	RetainedBytes       string                 `json:"retained_bytes"`
	Types               []thumbnails.TypeStats `json:"types"`
	AllocatedBytesKnown bool                   `json:"allocated_bytes_known"`
}

type cacheCleanReply struct {
	RemovedBytes   string `json:"removed_bytes"`
	RemovedObjects string `json:"removed_objects"`
	SkippedLeases  string `json:"skipped_leases"`
}

func registerCache(server *mcp.Server, session *library.Session, options Options, writes bool) {
	cache := options.Thumbnails
	if cache == nil {
		return
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "gasset.framework.cache.stats", Description: "Read derived cache usage in the current workspace.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, cacheStatsReply, error) {
		stats, err := cache.Stats(ctx, session)
		return nil, cacheStatsReply{
			LogicalBytes: strconv.FormatInt(stats.LogicalBytes, 10), StoredBytes: strconv.FormatInt(stats.StoredBytes, 10),
			GeneratedBytes: strconv.FormatInt(stats.GeneratedBytes, 10), DownloadedBytes: strconv.FormatInt(stats.DownloadedBytes, 10),
			Objects: strconv.Itoa(stats.Objects), Stages: strconv.Itoa(stats.Stages), Leased: strconv.Itoa(stats.Leased),
			RetainedBytes: strconv.FormatInt(stats.RetainedBytes, 10), Types: stats.Types,
			AllocatedBytesKnown: stats.AllocatedBytesKnown,
		}, err
	})
	registerCachePolicy(server, options)
	if writes {
		mcp.AddTool(server, &mcp.Tool{
			Name: "gasset.framework.cache.clean", Description: "Clear unleased derived cache for the current workspace.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, request cacheCleanRequest) (*mcp.CallToolResult, cacheCleanReply, error) {
			cleanup, err := cache.Clean(ctx, session, request.EnforceQuota)
			return nil, cacheCleanReply{strconv.FormatInt(cleanup.RemovedBytes, 10),
				strconv.Itoa(cleanup.RemovedObjects), strconv.Itoa(cleanup.SkippedLeases)}, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name: "gasset.framework.cache.rebuild", Description: "Invalidate derived cache types for regeneration on demand.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, request cacheRebuildRequest) (*mcp.CallToolResult, thumbnails.RebuildResult, error) {
			rebuilt, err := cache.Rebuild(ctx, session, request.Types)
			return nil, rebuilt, err
		})
	}
}

func registerCachePolicy(server *mcp.Server, options Options) {
	cache := options.Thumbnails
	if cache == nil {
		return
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "gasset.framework.cache.settings", Description: "Read the application cache quota and periodic cleanup settings.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, cacheSettingsReply, error) {
		return nil, cachePolicyReply(cache.Policy()), cache.PolicyError()
	})
	if options.Administration {
		mcp.AddTool(server, &mcp.Tool{
			Name: "gasset.framework.cache.configure", Description: "Persist application cache quota and periodic cleanup settings.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, request configureCacheRequest) (*mcp.CallToolResult, cacheSettingsReply, error) {
			quota, err := strconv.ParseInt(request.QuotaBytes, 10, 64)
			if err != nil {
				return nil, cacheSettingsReply{}, errors.New("cache quota must be a decimal byte count")
			}
			err = cache.UpdatePolicy(ctx, func(policy thumbnails.Policy) thumbnails.Policy {
				policy.QuotaBytes, policy.AutoCleanup, policy.IntervalSeconds = quota, request.AutoCleanup, request.IntervalSeconds
				if request.GeneratedDays != nil {
					policy.GeneratedRetentionDays = *request.GeneratedDays
				}
				if request.DownloadedDays != nil {
					policy.DownloadedRetentionDays = *request.DownloadedDays
				}
				return policy
			})
			if err == nil {
				options.notifySettingsChange()
			}
			return nil, cachePolicyReply(cache.Policy()), err
		})
	}
}
