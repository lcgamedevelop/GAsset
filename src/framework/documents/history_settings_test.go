package documents

import "testing"

func TestHistorySettingsAreIndependentAndRevisionChecked(t *testing.T) {
	dir := t.TempDir()
	settings := OpenHistorySettings(dir)
	read := func(store *HistorySettings, provider string, limit int) HistoryPreference {
		t.Helper()
		value, err := store.Snapshot(provider)
		if err != nil || value.Limit != limit {
			t.Fatalf("%s history settings: %+v (%v)", provider, value, err)
		}
		return value
	}
	initial := read(settings, "mind-maps", DefaultHistoryLimit)
	changed, err := settings.Configure(t.Context(), "mind-maps", 48, initial.Revision)
	if err != nil || changed.Limit != 48 || changed.Revision <= initial.Revision {
		t.Fatalf("configure: %+v (%v)", changed, err)
	}
	if _, err := settings.Configure(t.Context(), "mind-maps", 49, initial.Revision); err == nil {
		t.Fatal("configuration accepted an old revision")
	}
	for _, limit := range []int{0, 1001} {
		if _, err := settings.Configure(t.Context(), "mind-maps", limit, changed.Revision); err == nil {
			t.Fatalf("configuration accepted count %d", limit)
		}
	}
	reopened := OpenHistorySettings(dir)
	read(reopened, "mind-maps", 48)
	read(reopened, "class-diagrams", DefaultHistoryLimit)
	read(reopened, "artboards", DefaultHistoryLimit)
}
