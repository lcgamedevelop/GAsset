package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestFileDragActionPreservesPreferenceAndScope(t *testing.T) {
	source, foreign := &library.Session{}, &library.Session{}
	for _, test := range []struct {
		target     *library.Session
		preference preferences.InternalDropAction
		modifier   ui.Modifiers
		want       library.Action
	}{
		{source, "", 0, library.Move},
		{source, "", ui.Alt, library.Copy},
		{source, preferences.MoveOnInternalDrop, ui.Ctrl, library.Copy},
		{source, preferences.CopyOnInternalDrop, 0, library.Copy},
		{source, preferences.CopyOnInternalDrop, ui.Alt | ui.Ctrl, library.Move},
		{source, preferences.MoveOnInternalDrop, ui.Shift, library.Move},
		{foreign, preferences.CopyOnInternalDrop, ui.Ctrl, library.Copy},
		{foreign, preferences.MoveOnInternalDrop, 0, library.Copy},
	} {
		if got := fileDragAction(source, test.target, test.preference, test.modifier); got != test.want {
			t.Errorf("same scope=%v, preference=%q, modifiers=%v: got %q, want %q", test.target == source, test.preference, test.modifier, got, test.want)
		}
	}
}

func TestInternalDragHighlightsFolderInEachFileView(t *testing.T) {
	for _, mode := range []string{"Details", "Grid", "Tree"} {
		t.Run(mode, func(t *testing.T) {
			place := library.ViewState{RootID: "root", Directory: ".", Mode: mode}
			group := newFilePaneGroup("home", place)
			pane := group.first()
			pane.rows = []library.Reference{{ID: 1, Name: "target-folder", Directory: true}, {ID: 2, Name: "source.txt"}}
			pane.entries = map[int64]library.Entry{
				1: {ID: 1, Name: "target-folder", RootID: "root", Relative: "target-folder", Directory: true},
				2: {ID: 2, Name: "source.txt", RootID: "root", Relative: "source.txt", Type: library.FileType{Provider: "Unregistered"}},
			}
			seedTestOutline(pane)
			done := make(chan struct{})
			close(done)
			d := Desktop{
				settings:  library.Settings{Active: "home", Sort: library.DefaultSort()},
				filePanes: map[string]*filePaneGroup{"home": group},
				sessions:  map[string]*sessionOpen{"home": {done: done, value: &library.Session{Context: t.Context()}}},
			}
			tester := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Fill().Children(func() {
					pane.dropActive, pane.dropDestination = false, ""
					width, _ := c.Size()
					d.results(c, pane, width)
				})
			}, 660, 420)
			source, sourceOK := tester.Find("source.txt")
			target, targetOK := tester.Find("target-folder")
			if !sourceOK || !targetOK {
				t.Fatal("file view did not build its rows")
			}
			x, y := source.X+source.W/2, source.Y+source.H/2
			dropX, dropY := target.X+target.W/2, target.Y+target.H/2
			if mode != "Grid" {
				x, dropX = source.X+60, target.X+60
			}
			tester.Press(x, y)
			tester.Move(x, y+10)
			tester.Move(dropX, dropY)
			if !pane.dropActive || pane.dropDestination != "target-folder" || pane.dropAction != library.Move {
				t.Fatalf("configured target not reached: active=%v, target=%q, action=%q, source=%+v, target bounds=%+v", pane.dropActive, pane.dropDestination, pane.dropAction, source, target)
			}
			tester.HoldModifiers(ui.Alt)
			if pane.dropAction != library.Copy {
				t.Fatalf("modifier did not update action, got %q", pane.dropAction)
			}
			tester.Key(0, ui.KeyEscape)
			tester.Release(dropX, dropY)
		})
	}
}
