package desktop

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

type countScale struct {
	divisor uint64
	unit    string
}

var chineseCountScales = []countScale{{10_000, "ten_thousand"}, {1_000, "thousand"}}
var englishCountScales = []countScale{
	{1_000_000_000_000, "trillion"}, {1_000_000_000, "billion"}, {1_000_000, "million"}, {1_000, "thousand"},
}

func (d *Desktop) formatCount(c *ui.Context, count uint64) string {
	return formatCount(count, c.Locale(), d.pluginUI.settings.values.NumberFormat)
}

func formatCount(count uint64, locale string, style preferences.NumberFormat) string {
	if style == preferences.GroupedNumbers {
		return groupCountDigits(count)
	}
	scales := englishCountScales
	if strings.HasPrefix(locale, "zh") {
		scales = chineseCountScales
	}
	for i, scale := range scales {
		threshold := scale.divisor
		if i+1 < len(scales) {
			// Promote when rounding in the smaller unit reaches this scale.
			threshold -= scales[i+1].divisor / 20
		}
		if count < threshold {
			continue
		}
		tenths := count/scale.divisor*10 + (count%scale.divisor*10+scale.divisor/2)/scale.divisor
		text := groupCountDigits(tenths / 10)
		if fraction := tenths % 10; fraction != 0 {
			text += "." + strconv.FormatUint(fraction, 10)
		}
		return text + surfaceLabel(locale, "gasset.framework.number."+scale.unit)
	}
	return strconv.FormatUint(count, 10)
}

func groupCountDigits(count uint64) string {
	digits := strconv.FormatUint(count, 10)
	if len(digits) <= 3 {
		return digits
	}
	lead := (len(digits)-1)%3 + 1
	var text strings.Builder
	text.WriteString(digits[:lead])
	for start := lead; start < len(digits); start += 3 {
		text.WriteByte(',')
		text.WriteString(digits[start : start+3])
	}
	return text.String()
}
