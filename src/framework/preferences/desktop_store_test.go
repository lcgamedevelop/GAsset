package preferences

import "testing"

func TestDesktopStoreAppliesOnlyEditedFieldsAndPublishesAfterSave(t *testing.T) {
	directory := t.TempDir()
	store := OpenDesktop(directory)
	before := DefaultDesktop()
	local := before
	local.Terminal.FontSize = 20
	patch := DesktopChanges(before, local)
	hide := true
	position := TerminalRight
	published := make([]Desktop, 0, 2)
	store.OnChanged(func() {
		snapshot, err := store.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		persisted, err := LoadDesktop(directory)
		if err != nil || persisted != snapshot {
			t.Fatalf("notification preceded the save: %+v, %v", persisted, err)
		}
		published = append(published, snapshot)
	})
	if _, err := store.Configure(t.Context(), DesktopPatch{ShowHidden: &hide, Terminal: &TerminalPatch{Position: &position}}); err != nil {
		t.Fatal(err)
	}
	next, err := store.Configure(t.Context(), patch)
	if err != nil || !next.ShowHidden || next.Terminal.Position != position || next.Terminal.FontSize != 20 {
		t.Fatalf("latest values were not merged: %+v, %v", next, err)
	}
	if len(published) != 2 || published[1] != next {
		t.Fatalf("unexpected change notifications: %+v", published)
	}
	invalid := 200
	if _, err := store.Configure(t.Context(), DesktopPatch{FontSize: &invalid}); err == nil || len(published) != 2 {
		t.Fatal("an invalid setting was committed or published")
	}
}
