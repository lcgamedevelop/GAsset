package desktop

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

type unitySettingsDraft struct {
	saved, value plugins.UnitySettings
	revision     uint64
	problem      error
	savedNotice  bool
	projects     plugins.UnityProjects
	projectErr   error
	projectBusy  bool
	scanPending  bool
	session      *library.Session
}

func unitySettingsLabel(locale, label string) string {
	return surfaceLabel(locale, "gasset.types.unity.settings."+label)
}

func readUnitySettingsDraft(service *plugins.UnityService) unitySettingsDraft {
	settings, revision, err := service.Settings()
	draft := unitySettingsDraft{saved: settings, value: settings, revision: revision, problem: err}
	draft.value.Patterns = slices.Clone(settings.Patterns)
	return draft
}

func (draft *unitySettingsDraft) reload(service *plugins.UnityService) {
	next := readUnitySettingsDraft(service)
	draft.saved, draft.value, draft.revision, draft.problem = next.saved, next.value, next.revision, next.problem
	draft.savedNotice = false
}

func (draft *unitySettingsDraft) sync(service *plugins.UnityService, key string, restore bool) {
	next := readUnitySettingsDraft(service)
	if next.problem != nil || next.revision == draft.revision && !restore {
		return
	}
	if draft.value.AutoDetect == draft.saved.AutoDetect || restore && (key == "" || key == "auto_detect_projects") {
		draft.value.AutoDetect = next.value.AutoDetect
	}
	if draft.value.AutoIgnore == draft.saved.AutoIgnore || restore && (key == "" || key == "auto_apply_ignores") {
		draft.value.AutoIgnore = next.value.AutoIgnore
	}
	if slices.Equal(draft.value.Patterns, draft.saved.Patterns) || restore && (key == "" || key == "default_ignore_patterns") {
		draft.value.Patterns = next.value.Patterns
	}
	draft.saved, draft.revision, draft.problem = next.saved, next.revision, nil
	draft.savedNotice = false
}

func (d *Desktop) unityPluginSettings(c *ui.Context) {
	if d.providers == nil || d.providers.Unity() == nil {
		return
	}
	service := d.providers.Unity()
	c = c.Key("unity-plugin-settings")
	state := &d.pluginUI.settings
	if state.unityDraft == nil {
		value := readUnitySettingsDraft(service)
		state.unityDraft = &value
	}
	draft := state.unityDraft
	pending := state.busy || draft.projectBusy
	if !pending {
		draft.sync(service, "", false)
	}
	dirty := !sameUnitySettings(draft.value, draft.saved)
	if draft.session != d.session {
		draft.session, draft.projects, draft.projectErr = d.session, plugins.UnityProjects{}, nil
		draft.projectBusy, draft.scanPending = false, false
		if d.session != nil && d.window != nil {
			d.loadUnityProjects(draft, nil)
		}
	}
	if draft.session != nil {
		scanning := draft.session.Status().Running
		if !draft.projectBusy {
			if draft.scanPending && !scanning && d.window != nil {
				d.loadUnityProjects(draft, nil)
			}
			draft.scanPending = scanning
		}
	}
	label := func(key string) string { return unitySettingsLabel(c.Locale(), key) }
	ui.Column(c).FillWidth().MinWidth(0).Children(func() {
		settingsActionRow(c.Key("unity-settings-actions"), func() {
			iconSettingsButton(c.Key("unity-discard"), settingsLabel(c, "settings.discard_changes"), pending || !dirty,
				func() { draft.reload(service) })
			iconSettingsButton(c.Key("unity-save"), appLabel(c, "plugin_settings.save"), pending || !dirty,
				func() { d.saveUnitySettings(draft, draft.value) })
		})
		if draft.problem != nil {
			ui.Text(c, draft.problem.Error()).Padding(4, settingsFormInset).Wrap().TextColor(c.Theme().Danger)
		} else if draft.savedNotice && !dirty {
			ui.Text(c, appLabel(c, "settings.persisted")).Padding(4, settingsFormInset).TextColor(c.Theme().TextMuted)
		}
		settingsSectionHeading(c.Key("rules-heading"), settingsLabel(c, "settings.section.unity_rules"))
		d.settingsPropertyRow(c.Key("settings-field-auto_detect_projects"), "unity", "auto_detect_projects", label("detect"), settingsLabel(c, "settings.hint.auto_detect_projects"), func() {
			ui.Checkbox(c.Key("unity-auto-detect"), &draft.value.AutoDetect, "").Label(label("detect")).Disabled(state.busy)
		})
		d.settingsPropertyRow(c.Key("settings-field-auto_apply_ignores"), "unity", "auto_apply_ignores", label("auto_ignore"), settingsLabel(c, "settings.hint.auto_apply_ignores"), func() {
			ui.Checkbox(c.Key("unity-auto-ignore"), &draft.value.AutoIgnore, "").Label(label("auto_ignore")).Disabled(state.busy)
		})
		const patternsKey = "default_ignore_patterns"
		patterns := c.Key("settings-field-" + patternsKey)
		patternsRow := settingsFieldRow(patterns, label("patterns"), settingsLabel(c, "settings.hint.default_ignore_patterns"), settingsPropertyWidth(c), state.focusedField == patternsKey, func() {
			d.settingsResetButton(patterns, label("patterns"), "unity", patternsKey).AlignSelf(ui.Start).
				Margin((max(30, c.Theme().FontSize+10)-settingsResetSize)/2, 0)
			ui.Column(c.Key("unity-patterns")).Grow(1).MinWidth(0).Gap(4).Children(func() {
				for index := range draft.value.Patterns {
					key := strconv.Itoa(index)
					ui.Row(c.Key("unity-pattern-row-" + key)).FillWidth().AlignItems(ui.Center).Gap(settingsRowGap).Children(func() {
						ui.TextInput(c.Key("unity-pattern-"+key), &draft.value.Patterns[index]).Label(label("patterns")).
							MinWidth(0).Grow(1).Height(max(30, c.Theme().FontSize+10)).Disabled(state.busy)
						iconSettingsButton(c.Key("unity-pattern-remove-"+key), appLabel(c, "ignore.remove"), state.busy, func() {
							draft.value.Patterns = slices.Delete(draft.value.Patterns, index, index+1)
						})
					})
				}
				ui.Row(c.Key("unity-pattern-actions")).FillWidth().AlignItems(ui.Center).Justify(ui.End).Children(func() {
					iconSettingsButton(c.Key("unity-pattern-add"), appLabel(c, "plugin_settings.add_entry"),
						state.busy || len(draft.value.Patterns) >= plugins.MaxUnityPatterns, func() { draft.value.Patterns = append(draft.value.Patterns, "") })
				})
			})
		})
		d.revealSetting(patternsKey, patternsRow)
		settingsSectionHeading(c.Key("unity-projects-header"), label("projects"))
		if draft.session == nil {
			ui.Text(c, appLabel(c, "cache.no_workspace")).TextColor(c.Theme().TextMuted)
		} else if draft.projectErr != nil {
			ui.Text(c, draft.projectErr.Error()).Wrap().TextColor(c.Theme().Danger)
		} else if len(draft.projects.Projects) == 0 {
			key := "plugin_settings.no_projects"
			if draft.projectBusy || !draft.projects.Complete {
				key = "plugin_settings.loading"
			}
			ui.Text(c, appLabel(c, key)).TextColor(c.Theme().TextMuted)
		}
		apply := label("apply")
		layout := newSettingsRecordLayout(c, settingsContentWidth(c), nil, settingsButtonColumn(c, nil, apply))
		for _, project := range draft.projects.Projects {
			for _, root := range draft.session.Workspace.Roots {
				if root.ID != project.RootID {
					continue
				}
				key := "unity-project-" + project.RootID + "/" + project.Directory
				row := c.Key(key)
				directory := filepath.Join(root.Path, filepath.FromSlash(project.Directory))
				layout.row(row, 48, "", func() {
					ui.Text(row, directory).MinWidth(0).Wrap().Tooltip(directory)
				}, func() {
					layout.button(row.Key("apply"), 0, apply, nil, pending || dirty).
						OnClick(func() { d.loadUnityProjects(draft, &project) })
				})
				settingsRowDivider(c.Key(key + "-rule"))
			}
		}
	})
}

func (d *Desktop) saveUnitySettings(draft *unitySettingsDraft, settings plugins.UnitySettings) {
	state := &d.pluginUI.settings
	if d.closing || state.busy {
		return
	}
	settings.Patterns = slices.Clone(settings.Patterns)
	revision, done := draft.revision, make(chan struct{})
	state.busy, state.writeDone = true, done
	service := d.providers.Unity()
	go func() {
		defer close(done)
		err := service.Configure(d.context, settings, revision)
		d.window.Update(func() {
			state.busy, state.writeDone = false, nil
			if err != nil {
				draft.problem = err
				return
			}
			draft.reload(service)
			draft.savedNotice = true
		})
	}()
}

func (d *Desktop) loadUnityProjects(draft *unitySettingsDraft, project *plugins.UnityProject) {
	session := draft.session
	if d.closing || draft.projectBusy || session == nil {
		return
	}
	end, err := session.BeginWork()
	if err != nil {
		return
	}
	draft.projectBusy, draft.projectErr = true, nil
	service := d.providers.Unity()
	go func() {
		defer end()
		ctx := session.Context
		var applyErr error
		if project != nil {
			result, err := service.ApplyIgnores(ctx, session, *project)
			applyErr = err
			if err == nil && !result.Found {
				applyErr = errors.New("the selected Unity project is no longer present")
			}
		}
		projects, err := service.Projects(ctx, session)
		d.window.Update(func() {
			if draft.session != session || d.closing || ctx.Err() != nil {
				return
			}
			draft.projects, draft.projectErr, draft.projectBusy = projects, errors.Join(applyErr, err), false
			if project != nil && applyErr == nil {
				draft.savedNotice = true
			}
		})
	}()
}
