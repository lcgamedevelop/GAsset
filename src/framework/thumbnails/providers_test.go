package thumbnails

import (
	"os"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
)

func TestProvidersReportActiveExtensionCandidates(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host, err := plugins.OpenHost(t.Context(), t.TempDir(), executable)
	if err != nil {
		t.Fatal(err)
	}
	service := New(t.Context(), t.TempDir(), host, nil, documents.Compilers{})
	defer service.Close()

	candidates, err := service.Providers(" MMD ")
	if err != nil || len(candidates) != 2 {
		t.Fatalf("Mermaid candidates: %+v, %v", candidates, err)
	}
	for _, candidate := range candidates {
		if !candidate.RequiresProbe || !candidate.Available {
			t.Fatalf("Mermaid provider omitted its probe: %+v", candidate)
		}
	}
	if err := host.SetEnabled("mind-maps", false); err != nil {
		t.Fatal(err)
	}
	candidates, err = service.Providers(".mmd")
	if err != nil || len(candidates) != 1 || candidates[0].PluginID != "class-diagrams" {
		t.Fatalf("candidates after disabling provider: %+v, %v", candidates, err)
	}
	candidates, err = service.Providers(".txt")
	if err != nil || len(candidates) != 0 {
		t.Fatalf("unexpected text candidate: %+v, %v", candidates, err)
	}
}
