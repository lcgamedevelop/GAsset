package plugins

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestBuiltInResourceTypesProvideDistinctIcons(t *testing.T) {
	host, err := OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[[sha256.Size]byte]string)
	for _, provider := range host.Packages() {
		for _, kind := range provider.Types {
			name := provider.ID + "/" + kind.ID
			if _, ok := host.ResourceIcon(provider.ID, kind.ID); !ok {
				t.Errorf("%s has no registered icon", name)
				continue
			}
			data, err := os.ReadFile(filepath.Join(provider.Source, kind.Icon))
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			digest := sha256.Sum256(data)
			if previous, ok := seen[digest]; ok {
				t.Errorf("%s and %s share the same artwork", name, previous)
			}
			seen[digest] = name
		}
	}
}

func TestReadPackageValidatesDeclaredResourceIcon(t *testing.T) {
	const artwork = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" fill="#4983cc"/></svg>`
	for _, test := range []struct {
		name  string
		icon  string
		files map[string]string
		valid bool
	}{
		{name: "declared", icon: "icons/shape.svg", files: map[string]string{"icons/shape.svg": artwork}, valid: true},
		{name: "omitted", valid: true},
		{name: "missing", icon: "icons/shape.svg"},
		{name: "outside package", icon: "../shape.svg"},
		{name: "invalid artwork", icon: "icons/shape.svg", files: map[string]string{"icons/shape.svg": "not an icon"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			archivePath := filepath.Join(t.TempDir(), "provider.zip")
			file, err := os.Create(archivePath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			archive := zip.NewWriter(file)
			manifest := sdk.Manifest{ID: "example-icons", Name: "Example Icons", Version: "1.0.0",
				Protocol: sdk.ProtocolVersion, Executables: map[string]string{platform(): "worker"},
				Actions: []string{"inspect"}, Types: []sdk.ResourceType{
					{ID: "shape", Label: "Shape", Extensions: []string{".shape"}, Icon: test.icon},
				},
			}
			manifestFile, err := archive.Create("manifest.json")
			if err != nil {
				t.Fatal(err)
			}
			if err := json.NewEncoder(manifestFile).Encode(manifest); err != nil {
				t.Fatal(err)
			}
			if _, err := archive.Create("worker"); err != nil {
				t.Fatal(err)
			}
			for name, data := range test.files {
				entry, err := archive.Create(name)
				if err == nil {
					_, err = io.WriteString(entry, data)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			candidate, err := ReadPackage(archivePath)
			if !test.valid {
				if err == nil {
					t.Fatal("invalid icon was accepted")
				}
				return
			}
			if err != nil || candidate.Types[0].Icon != test.icon {
				t.Fatalf("icon declaration was not read: %+v, %v", candidate.Types, err)
			}
		})
	}
}
