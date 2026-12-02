package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
)

type taskState struct {
	show  bool
	table ui.ListState
}

type taskRow struct {
	tasks.Record
	profileID string
	profile   string
	feed      *remoteTaskFeed
}

func (d *Desktop) activeTaskRows() []taskRow {
	var rows []taskRow
	if d.runtime != nil {
		for _, record := range d.runtime.Tasks.SnapshotFor(func(record tasks.Record) bool {
			return record.Kind != "cache.thumbnail" || record.Owner == ""
		}) {
			rows = append(rows, taskRow{Record: record})
		}
	}
	for _, profile := range d.remote.profiles {
		if feed := d.remote.taskFeeds[profile.ID]; feed != nil {
			for _, record := range feed.rows {
				rows = append(rows, taskRow{Record: record, profileID: profile.ID, profile: profile.Name, feed: feed})
			}
		}
	}
	slices.SortFunc(rows, func(a, b taskRow) int {
		if order := a.Started.Compare(b.Started); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return rows
}

func (d *Desktop) taskCenter(c *ui.Context) {
	ui.Modal(c.Key("task-center"), &d.tasks.show, func() {
		width, height := c.Size()
		width = min(960, width-40)
		rows := d.activeTaskRows()
		c.After(250 * time.Millisecond)
		ui.Column(c).Width(width).Padding(18).Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, appLabel(c, "tasks.open")).Bold().FontSize(18).Grow(1)
				settingsButton(c.Key("close"), appLabel(c, "modal.close")).OnClick(func() { d.tasks.show = false })
			})
			d.activeTaskTable(c, rows, width-36, min(440, max(144, height-126)))
		})
	})
	if !d.tasks.show {
		d.tasks.table = ui.ListState{}
	}
	d.remoteRecoveryDialog(c)
	d.remoteSyncReviewDialog(c)
}

func (d *Desktop) activeTaskTable(c *ui.Context, rows []taskRow, width, maxHeight float32) {
	rowHeight := max(36, c.Theme().FontSize+14)
	headerHeight := max(32, c.Theme().FontSize+12)
	bodyHeight := min(maxHeight-headerHeight, rowHeight*float32(max(2, len(rows))))
	width -= 16
	columns := []ui.TableColumn{
		{ID: "name", Width: width * 0.21},
		{ID: "target", Width: width * 0.25},
		{ID: "phase", Width: width * 0.16},
		{ID: "progress", Width: width * 0.13},
		{ID: "elapsed", Width: width * 0.10},
		{ID: "actions", Width: width * 0.15},
	}
	for i := range columns {
		columns[i].Title = appLabel(c, "task.column."+columns[i].ID)
		columns[i].Fixed = true
	}
	state := &d.tasks.table
	state.RowHeight = rowHeight
	state.Label = func(index int) string { return appLabel(c, "task.kind."+rows[index].Kind) }
	state.Key = func(index int) any { return [2]string{rows[index].profileID, rows[index].ID} }
	workspaceTableFrame(c, headerHeight).FillWidth().Height(headerHeight + bodyHeight).Children(func() {
		ui.Table(c.Key("tasks"), state, columns, len(rows), func(row, col int) {
			ui.Row(c).Grow(1).FillHeight().MinWidth(0).Clip().Gap(6).AlignItems(ui.Center).Children(func() {
				d.taskCell(c, rows[row], columns[col].ID)
			})
		}).FillWidth().FillHeight()
		if len(rows) == 0 {
			ui.Column(c).Absolute().Top(headerHeight).Bottom(0).Left(0).Right(0).Center().PassThrough().Children(func() {
				ui.Text(c, appLabel(c, "task.idle")).TextColor(paletteColors(c).muted)
			})
		}
	})
}

func (d *Desktop) taskCell(c *ui.Context, row taskRow, column string) {
	stopping := row.Stopping || row.feed != nil && row.feed.requests[row.ID]
	switch column {
	case "name":
		settingsLine(c, appLabel(c, "task.kind."+row.Kind))
	case "target":
		parts := make([]string, 0, 3)
		for _, value := range []string{row.profile, row.Scope.Name, row.Target} {
			if value != "" {
				parts = append(parts, value)
			}
		}
		settingsLine(c, strings.Join(parts, " / "))
	case "phase":
		label := appLabel(c, "task.phase."+row.Phase)
		if stopping {
			label = appLabel(c, "task.state.cancel_requested")
			if row.Control == "pause" {
				label = appLabel(c, "task.phase.pausing")
			}
		}
		settingsLine(c, label)
	case "progress":
		if row.Total <= 0 {
			ui.Spinner(c).Size(15, 15).Label(appLabel(c, "task.phase."+row.Phase))
		}
		if progress := taskProgress(row.Record); progress != "" {
			settingsLine(c, progress).FontFeatures("tnum")
		}
	case "elapsed":
		label := "—"
		if !row.Started.IsZero() {
			label = taskElapsed(c.Now().Sub(row.Started))
		}
		settingsLine(c, label).FontFeatures("tnum")
	case "actions":
		if row.Control == "" {
			return
		}
		label := appLabel(c, "task.cancel")
		if row.Control == "pause" {
			label = remoteSyncLabel(c, "pause")
		}
		settingsButton(c.Key("stop"), label).Disabled(stopping).OnClick(func() {
			if row.feed == nil {
				if row.Kind == "cache.thumbnail" {
					d.runtime.Tasks.Stop(row.ID, func(record tasks.Record) bool {
						return record.Owner == "" && record.Scope == row.Scope
					})
				} else {
					d.runtime.Tasks.Stop(row.ID, nil)
				}
			} else {
				d.stopRemoteTask(row.feed, row.ID)
			}
		})
	}
}

func taskProgress(row tasks.Record) string {
	if row.Total > 0 {
		if row.Unit == "bytes" || row.Unit == "percent" {
			return fmt.Sprintf("%.0f%%", 100*float64(min(row.Done, row.Total))/float64(row.Total))
		}
		return fmt.Sprintf("%d / %d", row.Done, row.Total)
	}
	if row.Done > 0 {
		if row.Unit == "bytes" {
			return byteSize(row.Done)
		}
		return fmt.Sprint(row.Done)
	}
	return ""
}

func taskElapsed(elapsed time.Duration) string {
	seconds := int64(max(0, elapsed) / time.Second)
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}
