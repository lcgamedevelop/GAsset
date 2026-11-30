package desktop

import (
	"context"
	"slices"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
)

func (d *Desktop) providerSettingsResets(provider, key string) []settingsReset {
	var job settingsReset
	switch provider {
	case "unity":
		job = d.unitySettingsReset(key)
	case "image-thumbnails":
		job = d.thumbnailSettingsReset(key)
	default:
		if _, ok := documents.HistoryProvider(provider); ok {
			job = d.historySettingsReset(provider, key)
		}
	}
	if job == nil {
		return nil
	}
	return []settingsReset{job}
}

func sameUnitySettings(a, b plugins.UnitySettings) bool {
	return a.AutoDetect == b.AutoDetect && a.AutoIgnore == b.AutoIgnore && slices.Equal(a.Patterns, b.Patterns)
}

func (d *Desktop) unitySettingsReset(key string) settingsReset {
	if d.providers == nil || d.providers.Unity() == nil {
		return nil
	}
	service := d.providers.Unity()
	current, _, err := service.Settings()
	if err != nil {
		return nil
	}
	defaults := plugins.DefaultUnitySettings()
	apply := func(value plugins.UnitySettings) plugins.UnitySettings {
		if key == "" || key == "auto_detect_projects" {
			value.AutoDetect = defaults.AutoDetect
		}
		if key == "" || key == "auto_apply_ignores" {
			value.AutoIgnore = defaults.AutoIgnore
		}
		if key == "" || key == "default_ignore_patterns" {
			value.Patterns = slices.Clone(defaults.Patterns)
		}
		return value
	}
	display := current
	draft := d.pluginUI.settings.unityDraft
	if draft != nil {
		display = draft.value
	}
	if sameUnitySettings(display, apply(display)) && (key != "" || sameUnitySettings(current, apply(current))) {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		current, revision, err := service.Settings()
		if err != nil {
			return nil, err
		}
		if next := apply(current); !sameUnitySettings(current, next) {
			if err := service.Configure(ctx, next, revision); err != nil {
				return nil, err
			}
		}
		return func() {
			if draft != nil {
				draft.sync(service, key, true)
			}
		}, nil
	}
}

func sameThumbnailSettings(a, b thumbnails.CommonSettings) bool {
	return a.SizeMode == b.SizeMode && a.MaxSourceMiB == b.MaxSourceMiB &&
		a.MaxDecodeMegapixels == b.MaxDecodeMegapixels && slices.Equal(a.EnabledFormats, b.EnabledFormats)
}

func (d *Desktop) thumbnailSettingsReset(key string) settingsReset {
	service := d.runtime.Thumbnails
	if service == nil {
		return nil
	}
	current, _, err := service.CommonSettings()
	if err != nil {
		return nil
	}
	defaults := thumbnails.DefaultCommonSettings()
	apply := func(value thumbnails.CommonSettings) thumbnails.CommonSettings {
		if key == "" || key == "enabled_formats" {
			value.EnabledFormats = slices.Clone(defaults.EnabledFormats)
		}
		if key == "" || key == "size_mode" {
			value.SizeMode = defaults.SizeMode
		}
		if key == "" || key == "max_source_mib" {
			value.MaxSourceMiB = defaults.MaxSourceMiB
		}
		if key == "" || key == "max_decode_megapixels" {
			value.MaxDecodeMegapixels = defaults.MaxDecodeMegapixels
		}
		return value
	}
	display := current
	draft := d.pluginUI.settings.thumbnailDraft
	if draft != nil {
		display = draft.value()
	}
	if sameThumbnailSettings(display, apply(display)) && (key != "" || sameThumbnailSettings(current, apply(current))) {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		current, revision, err := service.CommonSettings()
		if err != nil {
			return nil, err
		}
		if next := apply(current); !sameThumbnailSettings(current, next) {
			if err := service.ConfigureCommon(ctx, next, revision); err != nil {
				return nil, err
			}
		}
		return func() {
			if draft != nil {
				draft.sync(service, key, true)
			}
		}, nil
	}
}

func (d *Desktop) historySettingsReset(provider, key string) settingsReset {
	if d.runtime.History == nil || key != "" && key != "history.visible_count" {
		return nil
	}
	current, err := d.runtime.History.Snapshot(provider)
	display := current.Limit
	draft := d.pluginUI.settings.historyDrafts[provider]
	if draft != nil {
		display = int(draft.limit)
	}
	if display == documents.DefaultHistoryLimit && (key != "" || err == nil && current.Limit == documents.DefaultHistoryLimit) {
		return nil
	}
	return func(ctx context.Context) (func(), error) {
		current, _ := d.runtime.History.Snapshot(provider)
		value, err := d.configureDocumentHistory(ctx, provider, documents.DefaultHistoryLimit, current.Revision)
		return func() {
			if draft != nil {
				draft.saved, draft.limit = value, float64(value.Limit)
			}
		}, err
	}
}
