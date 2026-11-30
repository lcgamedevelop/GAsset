package desktop

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

// Restore package switches without changing installations or provider settings.
func (d *Desktop) pluginSettingsReset() settingsReset {
	if d.remote.active != "" {
		state := &d.remote.plugins
		view, selected := d.remote.views[d.remote.active]
		current := d.remote.connections[view.profile.ID].client
		if !selected || !state.loaded || !state.admin || state.connection == nil || current != state.connection {
			return nil
		}
		var updates []automation.ProviderToggle
		for _, provider := range state.details.Providers {
			if provider.Bundled && !provider.Enabled {
				updates = append(updates, automation.ProviderToggle{ID: provider.Manifest.ID, Generation: provider.Generation, Enabled: true})
			}
		}
		if len(updates) == 0 {
			return nil
		}
		client, active := state.connection, d.remote.active
		return func(ctx context.Context) (_ func(), problem error) {
			defer func() {
				if problem != nil {
					d.publishSettingsChange(func() {
						if d.remote.active == active && state.connection == client {
							state.loaded = false
						}
					})
				}
			}()
			for _, update := range updates {
				if err := client.CallTool(ctx, "set_provider_enabled", remote.Workspace{}, update, &struct{}{}); err != nil {
					return nil, err
				}
			}
			var details automation.ProviderDetails
			if err := client.CallTool(ctx, "provider_details", remote.Workspace{}, struct{}{}, &details); err != nil {
				return nil, err
			}
			return func() {
				if d.remote.active == active && state.connection == client {
					state.details = details
				}
			}, nil
		}
	}
	if d.providers == nil {
		return nil
	}
	var updates []plugins.Package
	for _, provider := range d.pluginUI.packages {
		if provider.Builtin && !provider.Enabled {
			updates = append(updates, provider)
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return func(ctx context.Context) (_ func(), problem error) {
		defer func() {
			if problem != nil {
				d.publishSettingsChange(func() { d.providersChanged(nil) })
			}
		}()
		for _, provider := range updates {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := d.providers.SetEnabledExpected(provider.ID, provider.Generation, true); err != nil {
				return nil, err
			}
		}
		return func() { d.providersChanged(nil) }, nil
	}
}
