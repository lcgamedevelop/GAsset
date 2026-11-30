package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

var transferDefaultFields = []struct {
	key  string
	copy func(*library.TransferPolicy, library.TransferPolicy)
}{
	{"compression_min", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.CompressionMinBytes = src.CompressionMinBytes
	}},
	{"small_file_max", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.SmallFileMaxBytes = src.SmallFileMaxBytes
	}},
	{"batch_min", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.SmallBatchMinFiles = src.SmallBatchMinFiles
	}},
	{"batch_max", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.SmallBatchMaxFiles = src.SmallBatchMaxFiles
	}},
	{"savings", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.CompressionMinSavingsPct = src.CompressionMinSavingsPct
	}},
	{"file_max", func(dst *library.TransferPolicy, src library.TransferPolicy) { dst.FileMaxBytes = src.FileMaxBytes }},
	{"archive_max", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.ArchiveMaxBytes = src.ArchiveMaxBytes
	}},
	{"comparison_max", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.ComparisonMaxEntries = src.ComparisonMaxEntries
	}},
	{"checkpoint", func(dst *library.TransferPolicy, src library.TransferPolicy) {
		dst.CheckpointBytes = src.CheckpointBytes
	}},
}

func defaultTransferFields(value, defaults library.TransferPolicy, key string) library.TransferPolicy {
	for _, field := range transferDefaultFields {
		if key == "" || key == field.key {
			field.copy(&value, defaults)
		}
	}
	return value
}

func (host *remoteHostState) syncTransferPolicy(latest library.TransferPolicy, key string, restore bool) {
	if host.status.TransferPolicy == nil {
		host.draft = latest
		return
	}
	for _, field := range transferDefaultFields {
		before := host.draft
		field.copy(&before, *host.status.TransferPolicy)
		if before == host.draft || restore && (key == "" || key == field.key) {
			field.copy(&host.draft, latest)
		}
	}
}

func (d *Desktop) remotePolicyReset(key string) settingsReset {
	state := &d.remote
	host := &state.host
	active := state.active
	view, selected := state.views[active]
	connection, connected := state.connections[view.profile.ID]
	defaults, saved := host.status.TransferDefaults, host.status.TransferPolicy
	if !selected || !connected || host.view != active || defaults == nil || saved == nil {
		return nil
	}
	if defaultTransferFields(host.draft, *defaults, key) == host.draft &&
		(key != "" || defaultTransferFields(*saved, *defaults, key) == *saved) {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		status, err := connection.client.HostStatus(ctx)
		if err != nil {
			return nil, err
		}
		if status.TransferPolicy == nil || status.TransferDefaults == nil {
			return nil, errors.New("the resource server did not provide transfer defaults")
		}
		next := defaultTransferFields(*status.TransferPolicy, *status.TransferDefaults, key)
		if next != *status.TransferPolicy {
			next, err = connection.client.SetHostTransferPolicy(ctx, status.PolicyRevision, next)
			if err != nil {
				return nil, err
			}
		}
		status.TransferPolicy, status.PolicyRevision = &next, next.Revision()
		return func() {
			if state.active == active && host.view == active && state.connections[view.profile.ID].client == connection.client {
				host.syncTransferPolicy(next, key, true)
				host.status, host.checked, host.err = status, time.Now(), nil
				host.change++
			}
		}, nil
	}
}
