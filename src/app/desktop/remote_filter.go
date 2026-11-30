package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

type remoteFileFilter struct {
	fileFilterState
	open bool
}

func (d *Desktop) openRemoteFileFilter(view remoteBrowser) {
	state := &d.remote
	key := remoteViewKey(view.profile, view.workspace)
	connection, ok := state.connections[view.profile.ID]
	if !ok || state.active != key || state.busy {
		return
	}
	d.remoteAction(func(ctx context.Context) func() {
		var options plugins.FileExtensionOptions
		err := connection.client.CallTool(ctx, "gasset.framework.resource.file_extensions", view.workspace,
			map[string]string{"root_id": view.root.ID, "path": view.directory}, &options)
		var prepared *fileFilterOptions
		if err == nil {
			prepared = prepareFileFilterOptions(options)
		}
		return func() {
			if state.active != key {
				return
			}
			state.error = err
			if err == nil {
				state.filter = remoteFileFilter{fileFilterState: fileFilterState{options: prepared, selected: slices.Clone(view.extensions)}, open: true}
			}
		}
	})
}

func (d *Desktop) remoteFileFilterDialog(c *ui.Context, view remoteBrowser) {
	filter := &d.remote.filter
	ui.Modal(c.Key("remote-file-filter-dialog"), &filter.open, func() {
		width, height := c.Size()
		ui.Column(c).Width(min(400, max(width-36, 0))).Padding(16).Gap(8).Children(func() {
			ui.Text(c, filesLabel(c, "filter")).Bold()
			label := filesLabel(c, "filter.search_extensions")
			ui.TextInput(c.Key("search"), &filter.search).Search().Label(label).Placeholder(label).FillWidth()
			rows := filter.visibleRows(c, strings.TrimSpace(filter.search))
			if len(rows) == 0 {
				ui.Text(c, filesLabel(c, "filter.empty")).TextColor(c.Theme().TextMuted)
			} else {
				rowHeight := max(24, c.Theme().FontSize+10)
				filter.list.Key = func(index int) any { return rows[index].key }
				filter.list.RowHeight = rowHeight
				ui.List(c.Key("options"), &filter.list, len(rows), func(index int) {
					d.fileFilterOptionRow(c, &filter.fileFilterState, rows[index], rowHeight, nil)
				}).FillWidth().Height(min(float32(len(rows))*rowHeight, min(360, max(rowHeight, height-185))))
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Button(c, filesLabel(c, "filter.clear_all")).Disabled(len(filter.selected) == 0).
					OnClick(func() { filter.selected = nil })
				ui.Spacer(c)
				ui.Button(c, appLabel(c, "cancel")).OnClick(func() { filter.open = false })
				ui.PrimaryButton(c, appLabel(c, "remote.search.apply")).OnClick(func() {
					filter.open = false
					filtered := view
					filtered.extensions = slices.Clone(filter.selected)
					d.remoteBrowse(filtered, view.root, view.directory, view.applied, 0)
				})
			})
		})
	})
}
