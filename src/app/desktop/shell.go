package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

var shellFeatures = []struct {
	id     string
	title  string
	typeID string
}{
	{"files", "Files", ""},
	{"artboards", "UI Preview", "artboard"},
	{"class-diagrams", "Class Diagrams", "class"},
	{"mind-maps", "Mind Maps", "mindmap"},
	{"git", "Version Control", ""},
}

func (d *Desktop) featureAvailable(id string) bool {
	available, _ := d.featureStatus(id)
	return available
}

func (d *Desktop) featureStatus(id string) (available, builtin bool) {
	if view, remote := d.remote.views[d.remote.active]; remote {
		switch id {
		case "", "files":
			return true, true
		case "git":
			return view.git.generation != "", true
		default:
			return false, false
		}
	}
	if id == "" || id == "files" {
		return d.providers == nil || d.providers.ExplorerGeneration() != "", true
	}
	if d.providers == nil {
		return false, false
	}
	provider, available := d.providers.Find(id)
	return available, provider.Builtin
}

func (d *Desktop) workspaceContent(c *ui.Context, width, height float32) {
	if d.git.show || d.featureAvailable(d.shellPage) {
		d.content(c, width, height)
		return
	}
	workspace, found := d.workspace()
	if !found {
		d.content(c, width, height)
		return
	}
	ui.Column(c.Key("workspace-overview")).Fill().Gap(10).Padding(16).Children(func() {
		ui.Text(c, workspace.Name).TextColor(c.Theme().Accent)
		for _, root := range workspace.Roots {
			ui.Row(c.Key(root.ID)).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, root.Label()).SingleLine()
				ui.Spacer(c)
				ui.Text(c, root.Path).MinWidth(0).SingleLine().TextColor(c.Theme().TextMuted)
			})
		}
	})
}

func shellRow(c *ui.Context, title string, icon *ui.SVG, selected bool) ui.Element {
	return shellRowWithColor(c, title, icon, selected, c.Theme().Text)
}

func navigationRow(c *ui.Context, title string, icon *ui.SVG, selected bool) ui.Element {
	color := c.Theme().TextMuted
	if selected {
		color = c.Theme().Text
	}
	return shellRowWithColor(c, title, icon, selected, color).Padding(0, 10).Gap(8)
}

func shellRowWithColor(c *ui.Context, title string, icon *ui.SVG, selected bool, color ui.Color) ui.Element {
	return shellRowWithIcon(c, title, selected, color, func() {
		if icon != nil {
			ui.Icon(c, icon).Size(16, 16).Shrink(0).TextColor(color)
		}
	})
}

func (d *Desktop) iconRow(c *ui.Context, title, role string, selected, navigation bool) ui.Element {
	color := c.Theme().Text
	if navigation && !selected {
		color = c.Theme().TextMuted
	}
	row := shellRowWithIcon(c, title, selected, color, func() {
		d.applicationIcon(c, role, 16)
	})
	if navigation {
		return row.Padding(0, 10).Gap(8)
	}
	return row
}

func shellRowWithIcon(c *ui.Context, title string, selected bool, color ui.Color, draw func()) ui.Element {
	return shellRowBase(c, title, selected).Children(func() {
		if draw != nil {
			draw()
		}
		if title != "" {
			ui.Text(c, title).SingleLine().Shrink(1).TextColor(color)
		}
	})
}

func shellRowBase(c *ui.Context, title string, selected bool) ui.Element {
	row := ui.ButtonBase(c).Height(32).Padding(0, 6).Gap(6).AlignItems(ui.Center).Justify(ui.Start).Radius(10).
		Label(title).Selected(selected)
	fill := paletteColors(c)
	if selected {
		row.Background(fill.selected)
	} else if row.Hovered() {
		row.Background(fill.hover)
	}
	return row
}

type featureLanding uint8

const (
	resumeFeature featureLanding = iota
	openFeatureHistory
	openFeatureFolders
)

func (d *Desktop) openFeature(id, title, typeID string) {
	d.selectFeature(id, title, typeID, resumeFeature)
}

func (d *Desktop) selectFeature(id, title, typeID string, landing featureLanding) bool {
	if !d.featureAvailable(id) {
		return false
	}
	if d.remote.active != "" {
		return d.selectRemoteFeature(id)
	}
	pane := d.browser()
	if pane == nil || d.session == nil {
		return false
	}
	sameFeature := d.shellPage == id || id == "files" && d.shellPage == ""
	if sameFeature && d.remote.active == "" && pane.kind == typeID && landing == resumeFeature && id != "git" {
		d.resumeDocumentPage(pane)
		return true
	}
	if !sameFeature || d.remote.active != "" {
		d.suspendDocumentPage()
	} else if id != "git" {
		d.closePreview()
	}
	d.leaveRemote()
	if id == "git" {
		d.openGit(id)
		if d.git.show {
			d.shellPage = id
			d.saveWorkspaceFeature(id)
		}
		return d.git.show
	}
	d.closeGitPage()
	d.shellPage = id
	pane.kind = typeID
	remembered := pane.documentPages[typeID]
	pane.browsingDocuments = landing == openFeatureFolders || landing == resumeFeature && remembered.browsingFolders
	if landing != resumeFeature {
		delete(pane.documentPages, typeID)
	}
	pane.allRoots = typeID != ""
	if id == "files" {
		pane.collectionProvider, pane.collectionLabel = plugins.ExplorerID, ""
	} else {
		pane.collectionProvider, pane.collectionLabel = id, title
	}
	d.saveWorkspaceFeature(id)
	d.refreshSwitchedPane(pane)
	if typeID == "" && pane.pathNav.editing {
		d.suggestPath(pane)
	}
	if landing == resumeFeature {
		d.resumeDocumentPage(pane)
	}
	return true
}

func (d *Desktop) saveWorkspaceFeature(page string) {
	owner := d.settings.Active
	presentation := d.presentations[owner]
	presentation.FeatureType = preferences.WorkspaceFeatureForPage(page)
	d.saveWorkspacePresentation(owner, presentation)
}
