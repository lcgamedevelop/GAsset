package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type sortUpdate struct {
	spec    library.SortSpec
	version uint64
}

func (d *Desktop) startSortWriter() {
	d.sortRequests = make(chan sortUpdate, 1)
	d.sortDone = make(chan struct{})
	go func() {
		defer close(d.sortDone)
		for {
			var update sortUpdate
			select {
			case update = <-d.sortRequests:
			case <-d.context.Done():
				select {
				case update = <-d.sortRequests:
				default:
					return
				}
			}
			err := d.store.CommitSort(update.version, update.spec)
			d.window.Update(func() {
				if !d.closing {
					d.report(err)
					if d.store.SortVersion() == update.version {
						d.settings.Sort = d.store.Snapshot().Sort
						d.refreshPanes()
					}
				}
			})
		}
	}()
}

func (d *Desktop) setSort(spec library.SortSpec) {
	if d.closing || spec.Validate() != nil {
		return
	}
	version, err := d.store.ReserveSort(spec)
	if err != nil {
		d.report(err)
		return
	}
	update := sortUpdate{spec: spec, version: version}
	d.settings.Sort = spec
	select {
	case d.sortRequests <- update:
	default:
		select {
		case <-d.sortRequests:
		default:
		}
		d.sortRequests <- update
	}
	d.refreshPanes()
}

func (d *Desktop) sortMenu(c *ui.Context, menu *ui.Menu) {
	d.fileSortChoices(c, func(id, label string, checked bool) bool {
		return menu.Item(label).ID(id).Checked(checked).Chosen()
	}, menu.Separator)
}

func (d *Desktop) fileSortChoices(c *ui.Context, choose func(id, label string, checked bool) bool, separator func()) {
	fileSortChoices(c, d.settings.Sort, d.setSort, choose, separator)
}

func fileSortChoices(c *ui.Context, spec library.SortSpec, apply func(library.SortSpec), choose func(id, label string, checked bool) bool, separator func()) {
	for _, field := range []library.SortField{library.SortName, library.SortType, library.SortSize, library.SortModified} {
		id := string(field)
		if choose(id, filesLabel(c, "column."+id), spec.Field == field) {
			spec.Field = field
			apply(spec)
		}
	}
	separator()
	if choose("ascending", filesLabel(c, "sort.ascending"), !spec.Descending) {
		spec.Descending = false
		apply(spec)
	}
	if choose("descending", filesLabel(c, "sort.descending"), spec.Descending) {
		spec.Descending = true
		apply(spec)
	}
	separator()
	if choose("folders-first", filesLabel(c, "setting.foldersFirst"), spec.FoldersFirst) {
		spec.FoldersFirst = !spec.FoldersFirst
		apply(spec)
	}
}

func entrySizeLabel(c *ui.Context, entry library.Entry) string {
	return entrySizeInLocale(c.Locale(), entry)
}

func folderSizePending(entry library.Entry) bool {
	return entry.Directory && !entry.Ignored && (entry.Folder == nil || entry.Folder.State == library.FolderPending)
}

func entrySizeInLocale(locale string, entry library.Entry) string {
	if entry.Ignored {
		return surfaceLabel(locale, "gasset.explorer.size.ignored")
	}
	if !entry.Directory {
		return byteSize(entry.Size)
	}
	if folderSizePending(entry) {
		return surfaceLabel(locale, "gasset.explorer.size.calculating")
	}
	if entry.Folder.State == library.FolderPartial {
		return surfaceLabel(locale, "gasset.explorer.size.partial")
	}
	if entry.Folder.State != library.FolderReady {
		return surfaceLabel(locale, "gasset.explorer.size.failed")
	}
	return byteSize(entry.Folder.Bytes)
}

func (d *Desktop) calculateFolder(pane *browser, entry library.Entry) {
	if session := d.paneSession(pane); session != nil {
		session.CalculateFolder(entry.RootID, entry.Relative)
		d.refreshPane(pane)
	}
}
