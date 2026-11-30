package shortcuts

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTerminalShortcutsKeepNativeKeybindings(t *testing.T) {
	for _, binding := range terminalControlBindings {
		chord, ok := FromInput(binding.Mods, binding.Key)
		if !ok {
			continue
		}
		if _, err := (*Overrides)(nil).Apply(Patch{Bindings: map[string][]string{"terminal": {chord.String()}}}); err == nil {
			t.Errorf("accepted terminal control %s as a replacement", chord.Label())
		}
	}
	function, _ := FromInput(0, ui.KeyF7)
	if _, err := (*Overrides)(nil).Apply(Patch{Bindings: map[string][]string{"terminal": {function.String()}}}); err != nil {
		t.Fatal(err)
	}
}
