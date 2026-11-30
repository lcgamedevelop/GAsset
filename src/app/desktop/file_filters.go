package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const unregisteredFilterGroup = "unregistered"

type fileFilterState struct {
	selected             []string
	search               string
	options              *fileFilterOptions
	searchOptions        *fileFilterOptions
	searchBase           *fileFilterOptions
	preparedSearch       string
	focusChip            *string
	queryInput           ui.Handle
	cursor               int
	list                 ui.ListState
	rows                 []fileFilterRow
	rowSource            *fileFilterOptions
	rowSearch            string
	rowLocale            string
	expandedGroups       map[string]bool
	expandedSearchGroups map[string]bool
}

func (state *fileFilterState) hasPreparedSearch(options *fileFilterOptions, search string) bool {
	return search != "" && state.preparedSearch == search && state.searchBase == options && state.searchOptions.matches(options)
}

func (state *fileFilterState) apply(query *library.Query) {
	query.Extensions = append(query.Extensions, state.selected...)
	query.MatchExtensionCase = len(query.Extensions) != 0
}

func (state *fileFilterState) resetGroupExpansion() {
	state.expandedGroups, state.expandedSearchGroups, state.rowSource = nil, nil, nil
	state.list.Choose(-1)
}

func (state *fileFilterState) groupExpansion() *map[string]bool {
	if state.rowSearch != "" {
		return &state.expandedSearchGroups
	}
	return &state.expandedGroups
}

func (state *fileFilterState) groupExpanded(key string) bool {
	if expanded, specified := (*state.groupExpansion())[key]; specified {
		return expanded
	}
	return key != unregisteredFilterGroup || state.rowSearch != ""
}

func (state *fileFilterState) toggleGroup(key string) {
	expanded := state.groupExpanded(key)
	groups := state.groupExpansion()
	if *groups == nil {
		*groups = make(map[string]bool)
	}
	(*groups)[key] = !expanded
	state.rowSource = nil
}

type fileFilterRow struct {
	key, label string
	extension  string
	extensions []string
	heading    bool
}

func (state *fileFilterState) visibleRows(c *ui.Context, search string) []fileFilterRow {
	if state.rowSource == state.options && state.rowSearch == search && state.rowLocale == c.Locale() {
		return state.rows
	}
	if state.rowSearch != search {
		state.expandedSearchGroups = nil
		if search != "" {
			state.list.ScrollTo(0, ui.Start)
		}
	}
	state.rowSource, state.rowSearch, state.rowLocale = state.options, search, c.Locale()
	state.rows = nil
	if state.options == nil {
		return nil
	}
	for _, group := range state.options.groups {
		extensions, selectable := group.extensions, group.selectable
		if search != "" {
			extensions = extensionsContaining(extensions, search)
			selectable = extensionsContaining(selectable, search)
		}
		if len(extensions) == 0 {
			continue
		}
		label := filesLabel(c, "filter.unregistered")
		if group.key != unregisteredFilterGroup {
			label = localizedFilterLabel(c, group.provider+".name", featureLabel(c, group.provider, group.label))
		}
		state.rows = append(state.rows, fileFilterRow{key: group.key, label: label, heading: true, extensions: selectable})
		if state.groupExpanded(group.key) {
			for _, extension := range extensions {
				state.rows = append(state.rows, fileFilterRow{
					key: "extension:" + group.key + ":" + extension, label: fileFilterExtensionLabel(c, extension), extension: extension,
				})
			}
		}
	}
	return state.rows
}

func extensionsContaining(options []string, search string) []string {
	var filtered []string
	for _, extension := range options {
		if strings.Contains(extension, search) {
			filtered = append(filtered, extension)
		}
	}
	return filtered
}

func localizedFilterLabel(c *ui.Context, key, fallback string) string {
	label := surfaceLabel(c.Locale(), key)
	if label == key {
		return fallback
	}
	return label
}

func fileFilterExtensionLabel(c *ui.Context, extension string) string {
	if extension == "" {
		return filesLabel(c, "filter.no_extension")
	}
	return extension
}

func (d *Desktop) filter(c *ui.Context, pane *browser) {
	options, task, indexing := d.preparedFileFilter(pane)
	pane.fileFilter.options = options
	d.renderFileFilter(c, pane, task, indexing)
}

func (d *Desktop) renderFileFilter(c *ui.Context, pane *browser, task *fileFilterAttempt, indexing bool) {
	state := &pane.fileFilter
	width, height := c.Size()
	onChange := func() { d.refreshPane(pane) }
	ui.Column(c.Key("file-filter-menu")).Width(min(300, max(0, width-16))).Padding(10).Gap(6).Children(func() {
		queryLabel := filesLabel(c, "filter.search_extensions")
		query := ui.TextInput(c.Key("extension-search"), &state.search).Search().Bind(&state.queryInput).
			Label(queryLabel).Placeholder(queryLabel).FillWidth().
			OnChange(func() { d.requestFileFilterSearch(pane) })
		rows := state.visibleRows(c, strings.TrimSpace(state.search))
		if len(rows) != 0 {
			rowHeight := max(24, c.Theme().FontSize+10)
			state.list.Key = func(index int) any { return rows[index].key }
			state.list.Selected = &state.cursor
			state.list.RowHeight = rowHeight
			list := ui.List(c.Key("extension-options"), &state.list, len(rows), func(index int) {
				d.fileFilterOptionRow(c, state, rows[index], rowHeight, onChange)
			}).FillWidth().Height(min(float32(len(rows))*rowHeight, min(440, max(rowHeight, height-188))))
			query.OnShortcut(0, ui.KeyDown, func() {
				state.list.Choose(0)
				state.list.ScrollIntoView(0)
				list.Focus()
			})
			activate := func() {
				if state.cursor >= 0 && state.cursor < len(rows) && state.toggleChoice(rows[state.cursor]) {
					onChange()
				}
			}
			list.OnSubmit(activate).OnShortcut(0, ui.KeySpace, func() {
				if state.list.Focused(c) {
					activate()
				}
			})
			for _, direction := range []struct {
				key    ui.Key
				expand bool
			}{{ui.KeyLeft, false}, {ui.KeyRight, true}} {
				list.OnShortcut(0, direction.key, func() {
					if state.list.Focused(c) {
						state.moveGroup(rows, direction.expand)
					}
				})
			}
		} else if state.options != nil && !indexing && (task == nil || task.state == workspaceTaskCompleted) {
			ui.Text(c, filesLabel(c, "filter.empty")).TextColor(paletteColors(c).muted)
		}
		fileFilterTaskStatus(c, task, state.options, indexing)
		if len(state.selected) >= library.MaxExtensionFilters {
			ui.Text(c, fmt.Sprintf(filesLabel(c, "filter.limit"), library.MaxExtensionFilters)).Wrap().TextColor(paletteColors(c).muted)
		}
		ui.Button(c.Key("clear-menu-filters"), filesLabel(c, "filter.clear_all")).FillWidth().
			Disabled(len(state.selected) == 0).OnClick(func() { d.clearFileFilters(pane) })
	})
}

func (state *fileFilterState) moveGroup(rows []fileFilterRow, expand bool) {
	if state.cursor < 0 || state.cursor >= len(rows) {
		return
	}
	row := rows[state.cursor]
	if row.heading && state.groupExpanded(row.key) != expand {
		state.toggleGroup(row.key)
	} else if row.heading && expand && state.cursor+1 < len(rows) && !rows[state.cursor+1].heading {
		state.list.Choose(state.cursor + 1)
		state.list.ScrollIntoView(state.cursor)
	} else if !row.heading && !expand {
		for index := state.cursor - 1; index >= 0; index-- {
			if rows[index].heading {
				state.list.Choose(index)
				state.list.ScrollIntoView(index)
				break
			}
		}
	}
}

func fileFilterTaskStatus(c *ui.Context, task *fileFilterAttempt, options *fileFilterOptions, indexing bool) {
	status := ""
	switch {
	case task != nil && task.problem != nil:
		status = task.problem.Error()
	case task != nil && task.state == workspaceTaskRunning:
		status = appLabel(c, "task.kind."+task.kind)
	case task != nil && task.state == workspaceTaskCancelled:
		status = appLabel(c, "task.state."+task.state)
	case options == nil || indexing && !options.complete:
		status = filesLabel(c, "filter.discovering")
	case options.limited:
		status = filesLabel(c, "filter.limited")
	case !options.complete:
		status = filesLabel(c, "filter.partial")
	}
	if status != "" {
		ui.Text(c, status).Wrap().TextColor(paletteColors(c).muted)
	}
	if task != nil && task.retryAvailable() {
		ui.Button(c.Key("extension-retry"), filesLabel(c, "filter.retry")).OnClick(task.retry)
	}
}

func (d *Desktop) fileFilterOptionRow(c *ui.Context, state *fileFilterState, row fileFilterRow, height float32, onChange func()) {
	layout := ui.Row(c).FillWidth().Height(height).AlignItems(ui.Center)
	if !row.heading {
		layout.PaddingStart(c.Theme().Space(4))
	}
	layout.Children(func() {
		if row.heading {
			d.fileFilterGroupCheckbox(c, state, row, onChange)
		} else {
			fileFilterCheckbox(c.Key(row.key), state, row.extension, row.label, onChange)
		}
	})
}

func (d *Desktop) fileFilterGroupCheckbox(c *ui.Context, state *fileFilterState, row fileFilterRow, onChange func()) {
	missing := state.missingGroupChoices(row)
	checked := ui.CheckOff
	if missing < len(row.extensions) {
		checked = ui.CheckMixed
		if missing == 0 {
			checked = ui.CheckOn
		}
	}
	label := fmt.Sprintf(filesLabel(c, "filter.select_group"), row.label)
	var hint string
	switch {
	case len(row.extensions) == 0:
		hint = fmt.Sprintf(filesLabel(c, "filter.extension_length"), library.MaxFilterExtensionBytes)
	case missing > 0 && len(state.selected)+missing > library.MaxExtensionFilters:
		hint = fmt.Sprintf(filesLabel(c, "filter.group_limit"), library.MaxExtensionFilters)
	}
	heading := ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(c.Theme().Space(2))
	if hint != "" {
		heading.Tooltip(hint)
	}
	heading.Children(func() {
		ui.CheckboxState(c.Key("select-group"), &checked, "").Size(c.Theme().Space(4), 24).Center().
			Label(label).Tooltip(label).Description(hint).Disabled(hint != "").OnChange(func() {
			if state.toggleGroupChoices(row) && onChange != nil {
				onChange()
			}
		})
		expanded := state.groupExpanded(row.key)
		role, disclosure := "right", treeDisclosureClosed
		if expanded {
			role, disclosure = "down", treeDisclosureOpen
		}
		colors := paletteColors(c)
		toggle := ui.ButtonBase(c.Key("toggle-group")).Grow(1).MinWidth(0).Height(24).AlignItems(ui.Center).
			Gap(6).Padding(0, 4, 0, 0).Radius(4).Label(row.label).Expanded(expanded)
		if toggle.Hovered() {
			toggle.Background(colors.hover)
		}
		toggle.Children(func() {
			drawApplicationIcon(c, d.customIcons(), role, disclosure, 12).PassThrough()
			ui.Text(c, row.label).Grow(1).MinWidth(0).SingleLine().Bold().TextColor(colors.muted).PassThrough()
		}).OnClick(func() { state.toggleGroup(row.key) })
	})
}

func fileFilterCheckbox(c *ui.Context, state *fileFilterState, extension string, label string, onChange func()) {
	checked := slices.Contains(state.selected, extension)
	valid := library.FilterableExtension(extension)
	limited := !checked && len(state.selected) >= library.MaxExtensionFilters
	check := ui.Checkbox(c, &checked, label).FillWidth().MinWidth(0).Disabled(!valid || limited)
	if !valid {
		check.Tooltip(fmt.Sprintf(filesLabel(c, "filter.extension_length"), library.MaxFilterExtensionBytes))
	}
	check.OnClick(func() {
		if state.toggleChoice(fileFilterRow{extension: extension}) && onChange != nil {
			onChange()
		}
	})
}

func (state *fileFilterState) missingGroupChoices(row fileFilterRow) int {
	missing := len(row.extensions)
	for _, choice := range state.selected {
		if _, found := slices.BinarySearch(row.extensions, choice); found {
			missing--
		}
	}
	return missing
}

func (state *fileFilterState) toggleChoice(row fileFilterRow) bool {
	if row.heading {
		return state.toggleGroupChoices(row)
	}
	if index := slices.Index(state.selected, row.extension); index >= 0 {
		state.selected = slices.Delete(state.selected, index, index+1)
		return true
	}
	if !library.FilterableExtension(row.extension) || len(state.selected) >= library.MaxExtensionFilters {
		return false
	}
	state.selected = append(state.selected, row.extension)
	return true
}

func (state *fileFilterState) toggleGroupChoices(row fileFilterRow) bool {
	missing := state.missingGroupChoices(row)
	if len(row.extensions) == 0 || len(state.selected)+missing > library.MaxExtensionFilters {
		return false
	}
	if missing == 0 {
		state.selected = slices.DeleteFunc(state.selected, func(extension string) bool {
			_, found := slices.BinarySearch(row.extensions, extension)
			return found
		})
	} else {
		for _, extension := range row.extensions {
			if !slices.Contains(state.selected, extension) {
				state.selected = append(state.selected, extension)
			}
		}
	}
	return true
}

func (d *Desktop) activeFileFilters(c *ui.Context, pane *browser) {
	state := &pane.fileFilter
	height := max(26, c.Theme().FontSize+12)
	ui.Row(c.Key("active-file-filters")).FillWidth().Height(height).Padding(0, 4).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
		ui.ScrollHorizontal(c.Key("selected-filters")).MinWidth(0).Shrink(1).Height(height).Gap(4).AlignItems(ui.Center).
			Scrollbars(false).Children(func() {
			for _, extension := range state.selected {
				label := fileFilterExtensionLabel(c, extension)
				remove := fmt.Sprintf(filesLabel(c, "filter.remove"), label)
				button := d.fileFilterButton(c.Key(extension), label, remove, height, true)
				if state.focusChip != nil && extension == *state.focusChip {
					button.Focus()
					state.focusChip = nil
				}
				button.OnClick(func() {
					index := slices.Index(state.selected, extension)
					if index < 0 {
						return
					}
					state.selected = slices.Delete(state.selected, index, index+1)
					if button.Focused() {
						if len(state.selected) == 0 {
							pane.toolbarState.focusFilter = true
						} else {
							next := state.selected[min(index, len(state.selected)-1)]
							state.focusChip = &next
						}
					}
					d.refreshPane(pane)
				})
			}
		})
		label := filesLabel(c, "filter.clear_all")
		button := d.fileFilterButton(c.Key("clear-active-filters"), label, label, height, false)
		button.OnClick(func() {
			pane.toolbarState.focusFilter = button.Focused()
			d.clearFileFilters(pane)
		})
	})
}

func (d *Desktop) fileFilterButton(c *ui.Context, text, label string, height float32, dismiss bool) ui.Element {
	colors := paletteColors(c)
	button := ui.ButtonBase(c).Label(label).Height(height).Padding(0, 8).Shrink(0).Center().Radius(4).Border(1, colors.border)
	button.Background(colors.raised)
	if button.Hovered() || button.Pressed() {
		button.Background(colors.hover)
	}
	button.Children(func() {
		ui.Row(c).Gap(5).AlignItems(ui.Center).PassThrough().Children(func() {
			ui.Text(c, text).SingleLine().Role(ui.RoleNone).PassThrough()
			if dismiss {
				d.applicationIcon(c, "close", 12).PassThrough()
			}
		})
	})
	return button
}

func (d *Desktop) clearFileFilters(pane *browser) {
	pane.fileFilter.selected, pane.fileFilter.focusChip = nil, nil
	d.refreshPane(pane)
}
