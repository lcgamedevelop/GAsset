package desktop

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestGitComparisonKeepsItsPairAndLinksBothViewports(t *testing.T) {
	desktop := &Desktop{}
	desktop.git.file = "docs/layout.mmd"
	selection := &gitComparisonView{
		result: sdk.ComparisonResult{
			Difference: sdk.Difference{Before: "classDiagram\nclass Old", After: "classDiagram\nclass Updated"},
			Visual:     true, Text: true, ProviderID: "class-diagrams", ProviderGeneration: "current",
		},
		picture: [2]*ui.Bitmap{
			ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 150, 180))),
			ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 180, 220))),
		},
	}
	desktop.publishGitComparison(selection.result.Difference, selection)
	tester := ui.NewTester(func(c *ui.Context) { desktop.gitDiffPanel(c, 34, false) }, 750, 490)
	tester.SetLocale("en")
	left, ok := tester.AccessByRole(ui.RoleImage, "Index")
	if !ok {
		t.Fatal("index picture is missing")
	}
	if _, ok := tester.AccessByRole(ui.RoleImage, "Worktree"); !ok {
		t.Fatal("worktree picture is missing")
	}
	x, y := left.Bounds.X+left.Bounds.W/2, left.Bounds.Y+left.Bounds.H/2
	tester.Scroll(x, y, 0, -180)
	tester.Press(x, y)
	tester.Move(x+40, y+28)
	tester.Release(x+40, y+28)
	camera := selection.camera
	if camera.factor() <= 1 || camera.x == 0 || camera.y == 0 {
		t.Fatalf("zoom and drag did not change the shared camera: %+v", camera)
	}
	diff := desktop.git.diff
	if err := tester.Click("Text"); err != nil || desktop.git.visualComparison() || desktop.git.diff != diff {
		t.Fatalf("switch to captured text: %v", err)
	}
	if err := tester.Click("Visual"); err != nil || !desktop.git.visualComparison() || selection.camera != camera {
		t.Fatalf("restore the linked viewport: %v", err)
	}
	if err := tester.Click("Fit"); err != nil || selection.camera.factor() != 1 || selection.camera.x != 0 || selection.camera.y != 0 {
		t.Fatalf("fit both views: %v", err)
	}
	desktop.retireGitComparison(func(_, _ string) bool { return false })
	tester.Frame()
	if desktop.git.visualComparison() || desktop.git.diff != diff ||
		!tester.HasText("The visual comparison provider is unavailable") {
		t.Fatal("retiring the provider should withdraw both pictures and keep the text pair")
	}
}
