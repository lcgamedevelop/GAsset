package desktop

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/thumbnails"
)

type commonThumbnailDraft struct {
	saved    thumbnails.CommonSettings
	checked  [8]bool
	sizeMode string
	bytesMiB string
	pixelsMP string
	revision uint64
	problem  error
	success  bool
}

func loadCommonThumbnailDraft(service *thumbnails.Service) commonThumbnailDraft {
	settings, revision, err := service.CommonSettings()
	draft := commonThumbnailDraft{saved: settings, sizeMode: settings.SizeMode, bytesMiB: strconv.Itoa(settings.MaxSourceMiB),
		pixelsMP: strconv.Itoa(settings.MaxDecodeMegapixels), revision: revision, problem: err}
	for index, format := range thumbnails.CommonFormats() {
		draft.checked[index] = slices.Contains(settings.EnabledFormats, format)
	}
	return draft
}

func (draft *commonThumbnailDraft) value() thumbnails.CommonSettings {
	bytesMiB, _ := strconv.Atoi(strings.TrimSpace(draft.bytesMiB))
	pixelsMP, _ := strconv.Atoi(strings.TrimSpace(draft.pixelsMP))
	settings := thumbnails.CommonSettings{EnabledFormats: []string{}, SizeMode: draft.sizeMode,
		MaxSourceMiB: bytesMiB, MaxDecodeMegapixels: pixelsMP}
	for index, format := range thumbnails.CommonFormats() {
		if draft.checked[index] {
			settings.EnabledFormats = append(settings.EnabledFormats, format)
		}
	}
	return settings
}

func (draft *commonThumbnailDraft) sync(service *thumbnails.Service, key string, restore bool) {
	next := loadCommonThumbnailDraft(service)
	if next.problem != nil || next.revision == draft.revision && !restore {
		return
	}
	value := draft.value()
	if slices.Equal(value.EnabledFormats, draft.saved.EnabledFormats) || restore && (key == "" || key == "enabled_formats") {
		draft.checked = next.checked
	}
	if value.SizeMode == draft.saved.SizeMode || restore && (key == "" || key == "size_mode") {
		draft.sizeMode = next.sizeMode
	}
	if value.MaxSourceMiB == draft.saved.MaxSourceMiB || restore && (key == "" || key == "max_source_mib") {
		draft.bytesMiB = next.bytesMiB
	}
	if value.MaxDecodeMegapixels == draft.saved.MaxDecodeMegapixels || restore && (key == "" || key == "max_decode_megapixels") {
		draft.pixelsMP = next.pixelsMP
	}
	draft.saved, draft.revision, draft.problem, draft.success = next.saved, next.revision, nil, false
}

func (d *Desktop) commonThumbnailSettings(c *ui.Context) {
	if d.runtime == nil || d.runtime.Thumbnails == nil {
		return
	}
	service := d.runtime.Thumbnails
	c = c.Key("common-thumbnail-settings")
	state := &d.pluginUI.settings
	if state.thumbnailDraft == nil {
		value := loadCommonThumbnailDraft(service)
		state.thumbnailDraft = &value
	}
	draft := state.thumbnailDraft
	if !state.busy && service.CommonRevision() != draft.revision {
		draft.sync(service, "", false)
	}
	changed := !sameThumbnailSettings(draft.value(), draft.saved)
	l := func(key string) string { return surfaceLabel(c.Locale(), "gasset.thumbnail.common.settings."+key) }
	controlWidth := settingsChoiceWidth(c)
	field := func(key, title string, controls func()) {
		d.settingsPropertyRow(c.Key("settings-field-"+key), "thumbnails", key, title, settingsLabel(c, "settings.hint."+key), controls)
	}
	ui.Column(c).FillWidth().MinWidth(0).Children(func() {
		settingsActionRow(c.Key("thumbnail-controls"), func() {
			iconSettingsButton(c.Key("thumbnail-discard"), settingsLabel(c, "settings.discard_changes"), state.busy || !changed,
				func() { *draft = loadCommonThumbnailDraft(service) })
			iconSettingsButton(c.Key("thumbnail-save"), appLabel(c, "plugin_settings.save"), state.busy || !changed,
				func() { d.saveCommonThumbnailSettings(draft, draft.value()) })
		})
		if draft.problem != nil {
			ui.Text(c, draft.problem.Error()).Padding(4, settingsFormInset).Wrap().TextColor(c.Theme().Danger)
		} else if draft.success && !changed {
			ui.Text(c, appLabel(c, "settings.persisted")).Padding(4, settingsFormInset).TextColor(c.Theme().TextMuted)
		}
		settingsSectionHeading(c.Key("format-size-heading"), settingsLabel(c, "settings.section.formats_size"))
		field("enabled_formats", l("formats"), func() {
			ui.Row(c.Key("thumbnail-formats")).MinWidth(0).Grow(1).Wrap().AlignItems(ui.Center).Gap(settingsRowGap).Children(func() {
				for index, format := range thumbnails.CommonFormats() {
					checked := &draft.checked[index]
					ui.Checkbox(c.Key("thumbnail-format-"+format), checked, strings.ToUpper(format)).Disabled(state.busy)
				}
			})
		})
		field("size_mode", l("size"), func() {
			settingsChoiceButton(c, "thumbnail-size", l(strings.ToLower(draft.sizeMode)), state.busy, func(menu *ui.Menu) {
				for _, mode := range []string{"Automatic", "Small", "Large"} {
					if menu.Item(l(strings.ToLower(mode))).Checked(draft.sizeMode == mode).Chosen() {
						draft.sizeMode = mode
					}
				}
			}).Label(l("size"))
		})
		settingsSectionHeading(c.Key("source-limits-heading"), settingsLabel(c, "settings.section.source_limits"))
		for _, limit := range []struct {
			field, key, label string
			value             *string
		}{
			{"max_source_mib", "thumbnail-source-limit", l("source_limit"), &draft.bytesMiB},
			{"max_decode_megapixels", "thumbnail-decode-limit", l("pixel_limit"), &draft.pixelsMP},
		} {
			field(limit.field, limit.label, func() {
				ui.TextInput(c.Key(limit.key), limit.value).Label(limit.label).
					Width(controlWidth).MinWidth(0).Shrink(1).Height(max(30, c.Theme().FontSize+10)).Disabled(state.busy)
			})
		}
	})
}

func (d *Desktop) saveCommonThumbnailSettings(draft *commonThumbnailDraft, value thumbnails.CommonSettings) {
	state := &d.pluginUI.settings
	if state.busy || d.closing {
		return
	}
	revision := draft.revision
	done := make(chan struct{})
	state.busy, state.writeDone = true, done
	service := d.runtime.Thumbnails
	go func() {
		defer close(done)
		err := service.ConfigureCommon(d.context, value, revision)
		d.window.Update(func() {
			state.busy, state.writeDone = false, nil
			if err != nil {
				draft.problem, draft.success = err, false
				return
			}
			*draft = loadCommonThumbnailDraft(service)
			draft.success = true
		})
	}()
}
