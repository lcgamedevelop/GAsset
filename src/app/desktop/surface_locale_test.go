package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestFilesViewUsesShippingLabels(t *testing.T) {
	desktop := &Desktop{}
	pane := &browser{
		place: library.ViewState{Mode: "Details"},
		rows:  []library.Reference{{ID: 1, Name: "Source Text", Directory: true}},
		entries: map[int64]library.Entry{
			1: {ID: 1, RootID: "root", Name: "Source Text", Directory: true},
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		width, height := c.Size()
		desktop.filePane(c, pane, width, height)
	}, 800, 420)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	for _, label := range []string{"查找文件或文件夹", "类型过滤", "名称", "文件夹", "计算中", "Source Text"} {
		if _, ok := tester.Find(label); !ok {
			t.Errorf("Chinese view is missing %q", label)
		}
	}
	tester.SetLocale("en")
	tester.Frame()
	for _, label := range []string{"Search files", "Filter", "Name", "Folder", "Calculating", "Source Text"} {
		if _, ok := tester.Find(label); !ok {
			t.Errorf("English view is missing %q", label)
		}
	}
}

func TestFilesViewRasterFormatLabels(t *testing.T) {
	image := library.FileType{ID: "image", Label: "Image", Provider: "image-thumbnails"}
	pane := &browser{place: library.ViewState{Mode: "Details"}, selected: -1,
		entries: make(map[int64]library.Entry)}
	for i, item := range []struct {
		name string
		kind library.FileType
	}{
		{"Picture.PNG", image}, {"Scene.jpg", image}, {"Scan.TIF", image}, {"Movie.gif", image},
		{"Diagram.bmp", image}, {"Cover.webp", image}, {"Future.img", image},
		{"Foreign.png", library.FileType{ID: "image", Label: "Provider artwork", Provider: "custom-images"}},
		{"Unregistered.png", library.FileType{ID: "extension:.png", Label: ".png", Provider: "Unregistered"}},
	} {
		id := int64(i + 1)
		pane.rows = append(pane.rows, library.Reference{ID: id, Name: item.name})
		pane.entries[id] = library.Entry{ID: id, Name: item.name, Type: item.kind}
	}
	desktop := &Desktop{}
	tester := ui.NewTester(func(c *ui.Context) {
		width, height := c.Size()
		desktop.fileTableSurface(c, pane, width, workspaceTableHeaderHeight(c, height), "")
	}, 800, 420)
	for _, check := range []struct {
		locale string
		labels []string
	}{
		{"en", []string{"PNG image", "JPEG image", "TIFF image", "GIF image", "BMP image", "WebP image"}},
		{"zh-Hans", []string{"PNG 图像", "JPEG 图像", "TIFF 图像", "GIF 图像", "BMP 图像", "WebP 图像"}},
	} {
		tester.SetLocale(check.locale)
		for _, label := range append(check.labels, "Image", "Provider artwork", "png") {
			if !tester.HasText(label) {
				t.Errorf("%s Files table is missing %q: %v", check.locale, label, tester.Texts())
			}
		}
	}
}

func TestFilesFooterUsesOriginalExtension(t *testing.T) {
	desktop := &Desktop{}
	pane := &browser{selected: 0, rows: []library.Reference{{ID: 1}}, entries: make(map[int64]library.Entry)}
	tester := ui.NewTester(func(c *ui.Context) { desktop.filePaneFooter(c, pane, 940) }, 940, 80)
	for _, check := range []struct {
		name      string
		directory bool
		locale    string
		want      string
	}{
		{"Picture.PNG", false, "en", "PNG"},
		{"Picture.PNG", false, "zh-Hans", "PNG"},
		{"README", false, "en", "FILE"},
		{".gitignore", false, "en", "FILE"},
		{"trailing.", false, "en", "FILE"},
		{".config.JSON", false, "en", "JSON"},
		{"Folder.PNG", true, "en", "Folder"},
		{"Folder.PNG", true, "zh-Hans", "文件夹"},
	} {
		pane.entries[1] = library.Entry{
			ID: 1, Name: check.name, Directory: check.directory, Size: 5,
			Folder: &library.FolderSummary{State: library.FolderReady, Bytes: 5},
			Type:   library.FileType{ID: "image", Label: "Image", Provider: "image-thumbnails"},
		}
		tester.SetLocale(check.locale)
		tester.Frame()
		if caption := check.name + " · " + check.want + " · 5 B"; !tester.HasText(caption) {
			t.Errorf("%s footer is missing %q: %v", check.locale, caption, tester.Texts())
		}
	}
}

func TestFilesFooterTaskCenterBesideSize(t *testing.T) {
	d := &Desktop{}
	pane := &browser{place: library.ViewState{Mode: "Details"}}
	tester := ui.NewTester(func(c *ui.Context) {
		width, _ := c.Size()
		d.filePaneFooter(c, pane, width)
	}, 520, 80)
	status := ui.NewTester(d.statusBar, 520, 80)
	for _, locale := range []string{"en", "zh-Hans"} {
		tester.SetLocale(locale)
		tester.Frame()
		label := surfaceLabel(locale, "gasset.app.tasks.open")
		button, hasButton := tester.Find(label)
		size, hasSize := tester.Find(surfaceLabel(locale, "gasset.explorer.size"))
		if !hasButton || !hasSize || size.X < button.X+button.W || size.Y >= button.Y+button.H {
			t.Fatalf("%s footer did not place Task Center beside Size: %+v, %+v", locale, button, size)
		}
		if err := tester.Click(label); err != nil || !d.tasks.show {
			t.Fatalf("%s Task Center did not open: %v", locale, err)
		}
		d.tasks.show = false
		status.SetLocale(locale)
		status.Frame()
		if _, found := status.Find(label); found {
			t.Fatalf("%s shared status bar shows Task Center", locale)
		}
	}
}
