package desktop

import (
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

func TestLegacyCountFormatting(t *testing.T) {
	for _, test := range []struct {
		count  uint64
		locale string
		style  preferences.NumberFormat
		want   string
	}{
		{999, "en", preferences.CompactNumbers, "999"},
		{999_950, "en", preferences.CompactNumbers, "1M"},
		{9_950, "zh-Hans", preferences.CompactNumbers, "1万"},
		{486_087, "zh-Hans", preferences.CompactNumbers, "48.6万"},
		{486_087, "en", preferences.CompactNumbers, "486.1K"},
		{486_087, "zh-Hans", preferences.GroupedNumbers, "486,087"},
	} {
		if got := formatCount(test.count, test.locale, test.style); got != test.want {
			t.Errorf("format %d (%s, %s) = %q, expected %q", test.count, test.locale, test.style, got, test.want)
		}
	}
}
