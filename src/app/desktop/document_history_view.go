package desktop

import (
	"fmt"
	"path"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func historyLabel(c *ui.Context, key string) string {
	return surfaceLabel(c.Locale(), "gasset.app.document_history."+key)
}

func (d *Desktop) documentBackLabel(c *ui.Context, fallback string) string {
	if view := d.preview.markdown; view != nil && view.chooser {
		return fallback
	}
	switch d.preview.returnTo {
	case returnToFiles:
		return historyLabel(c, "back_files")
	case returnToHistory:
		return historyLabel(c, "back_"+d.preview.pane.kind)
	default:
		return fallback
	}
}

func (d *Desktop) documentHistoryPage(c *ui.Context, pane *browser) {
	view := d.historyView(pane)
	session := d.paneSession(pane)
	ui.Column(c.Key("document-history-" + pane.collectionProvider)).Fill().MinWidth(0).Padding(8).Gap(6).Children(func() {
		ui.Row(c).Height(32).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			title := featureLabel(c, pane.collectionProvider, pane.collectionLabel)
			d.drawDocumentIcon(c, pane.kind, 18, false)
			ui.Text(c, title).SingleLine().Bold()
			ui.Text(c, historyLabel(c, "recent")).SingleLine().TextColor(c.Theme().TextMuted)
			ui.Spacer(c)
			diagramTextButton(c, "document-browse-folders", historyLabel(c, "browse_folders"), session == nil).
				OnClick(func() { d.browseDocumentFolders(pane) })
		})
		if session == nil || view.loading && len(view.rows) == 0 {
			ui.Text(c, historyLabel(c, "loading")).TextColor(c.Theme().TextMuted)
		} else if view.problem != nil {
			ui.Row(c).Height(28).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, historyLabel(c, "failed")).TextColor(c.Theme().TextMuted).Tooltip(view.problem.Error())
				diagramTextButton(c, "document-history-retry", directoryLabel(c, "retry"), false).
					OnClick(func() { d.refreshDocumentHistory(pane, session) })
			})
		} else if len(view.rows) == 0 {
			ui.Text(c, historyLabel(c, "empty")).TextColor(c.Theme().TextMuted)
		}
		if session != nil {
			d.documentHistoryTable(c, pane, session, view)
		}
		ui.Text(c.Key("document-history-limit"), fmt.Sprintf(historyLabel(c, "limit"), view.limit)).
			TextColor(c.Theme().TextMuted).SingleLine()
	})
}

func (d *Desktop) documentHistoryTable(c *ui.Context, pane *browser, session *library.Session, view *documentHistoryView) {
	columns := []ui.TableColumn{
		{ID: "name", Title: directoryLabel(c, "name"), Width: 300, MinWidth: 120},
		{ID: "folder", Title: historyLabel(c, "folder"), Width: 280, MinWidth: 100},
		{ID: "opened", Title: historyLabel(c, "opened"), Width: 160, MinWidth: 110},
		{ID: "state", Title: historyLabel(c, "status"), Width: 122, MinWidth: 88},
	}
	state := &view.list
	state.Selected, state.RowHeight = &view.selected, max(32, c.Theme().FontSize+14)
	state.Key = func(index int) any { return view.rows[index].ID }
	colors := paletteColors(c)
	theme := *c.Theme()
	theme.Border, theme.Accent, theme.InactiveAccent, theme.AccentText = colors.divider, colors.selected, colors.selected, colors.text
	ui.Themed(c, &theme).FillWidth().Grow(1).MinHeight(0).Background(colors.surface).
		Border(1, colors.divider).Radius(theme.Radius).Clip().Children(func() {
		ui.Table(c.Key("document-history-table"), state, columns, len(view.rows), func(row, col int) {
			item := view.rows[row]
			disabled := item.State != library.DocumentAvailable
			ink, secondary := colors.text, colors.muted
			if disabled {
				ink, secondary = colors.disabled, colors.disabled
			}
			switch columns[col].ID {
			case "name":
				ui.Row(c).FillWidth().FillHeight().Gap(8).AlignItems(ui.Center).Children(func() {
					d.drawDocumentIcon(c, pane.kind, 16, disabled)
					ui.Text(c, path.Base(item.Path)).TextColor(ink).SingleLine().MinWidth(0)
				})
			case "folder":
				folder := documentHistoryFolder(session.Workspace.Roots, item)
				ui.Text(c, folder).TextColor(secondary).SingleLine().Tooltip(folder)
			case "opened":
				ui.Text(c, item.Opened.Local().Format("2006-01-02 15:04")).TextColor(secondary).SingleLine()
			case "state":
				ui.Text(c, historyLabel(c, string(item.State))).TextColor(secondary).SingleLine()
			}
		}).Fill().OnSubmit(func() {
			if view.selected < 0 || view.selected >= len(view.rows) {
				return
			}
			row := view.rows[view.selected]
			if row.State == library.DocumentAvailable {
				d.openDocumentHistory(session.Context, pane, row.ID, d.reportDiagramOpen)
			}
		})
	})
}

func documentHistoryFolder(roots []library.Root, item library.DocumentHistoryEntry) string {
	label := item.RootID
	for _, root := range roots {
		if root.ID == item.RootID {
			label = root.Label()
			break
		}
	}
	if folder := path.Dir(item.Path); folder != "." {
		return label + "/" + folder
	}
	return label
}

type documentHistorySettingsDraft struct {
	saved documents.HistoryPreference
	limit float64
	busy  bool
}

func (d *Desktop) documentHistorySettings(c *ui.Context, provider string) {
	settings, problem := d.runtime.History.Snapshot(provider)
	c = c.Key("document-history-settings-" + provider)
	state := &d.pluginUI.settings
	if state.historyDrafts == nil {
		state.historyDrafts = make(map[string]*documentHistorySettingsDraft)
	}
	draft := state.historyDrafts[provider]
	if draft == nil {
		draft = &documentHistorySettingsDraft{saved: settings, limit: float64(settings.Limit)}
		state.historyDrafts[provider] = draft
	}
	if !draft.busy && settings.Revision != draft.saved.Revision {
		if int(draft.limit) == draft.saved.Limit {
			draft.limit = float64(settings.Limit)
		}
		draft.saved = settings
	}
	if problem != nil {
		ui.Text(c, problem.Error()).TextColor(c.Theme().Danger).Padding(4, settingsFormInset).Wrap()
	}
	label := settingsLabel(c, "settings.history."+provider)
	d.settingsPropertyRow(c.Key("history.visible_count"), "history", provider+".visible_count",
		label, settingsLabel(c, "settings.history."+provider+".hint"), func() {
			disabled := draft.busy || state.busy || d.closing
			ui.NumberInput(c.Key("document-history-count"), &draft.limit, 1, library.MaxDocumentHistoryLimit, 1).
				MinWidth(0).Grow(1).Shrink(1).Label(label).Disabled(disabled)
			settingsFlatButton(c.Key("document-history-save"), appLabel(c, "plugin_settings.save"), nil).
				Disabled(disabled || problem == nil && int(draft.limit) == draft.saved.Limit).OnClick(func() {
				limit, revision := int(draft.limit), draft.saved.Revision
				draft.busy = true
				go func() {
					saved, err := d.configureDocumentHistory(d.context, provider, limit, revision)
					d.window.Update(func() {
						draft.busy = false
						if err == nil {
							draft.saved = saved
						}
						d.report(err)
					})
				}()
			})
		})
}

func (d *Desktop) refreshCurrentDocumentHistory(provider string) {
	pane := d.browser()
	if pane != nil && pane.collectionProvider == provider && !pane.browsingDocuments {
		if session := d.paneSession(pane); session != nil {
			d.refreshDocumentHistory(pane, session)
		}
	}
}
