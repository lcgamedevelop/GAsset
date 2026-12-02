package plugins

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const packageLimit = 256 << 20

type Package struct {
	sdk.Manifest
	Builtin        bool
	Enabled        bool
	Source         string
	InstallationID string
	Generation     string
	resourceIcons  map[string]media.IconArtwork
}

func builtinPackages(worker string) []Package {
	module := func(id, name string, types []sdk.ResourceType, actions ...string) Package {
		plugin := Package{
			Manifest: sdk.Manifest{
				ID: id, Name: name, Version: "1.0.0", Protocol: sdk.ProtocolVersion,
				Executables: map[string]string{platform(): worker}, Types: types, Actions: actions,
			},
			Builtin: true, Enabled: true,
		}
		for _, kind := range types {
			if kind.Renderer != "" {
				plugin.Capabilities = append(plugin.Capabilities, sdk.Capability{ID: "preview", Action: "inspect", Types: []string{kind.ID}})
				plugin.Views = append(plugin.Views, sdk.UIContribution{
					ID: kind.ID, Label: kind.Label, Kind: "collection", TypeIDs: []string{kind.ID},
				})
			}
		}
		return plugin
	}
	comparison := func(plugin Package, types ...string) Package {
		plugin.Actions = append(plugin.Actions, sdk.ComparisonCapability)
		plugin.Capabilities = append(plugin.Capabilities, sdk.Capability{
			ID: sdk.ComparisonCapability, Action: sdk.ComparisonCapability, Types: types,
		})
		return plugin
	}
	thumbnailProvider := func(plugin Package, kindIDs ...string) Package {
		plugin.Actions = append(plugin.Actions, sdk.ThumbnailCapability)
		plugin.Capabilities = append(plugin.Capabilities, sdk.Capability{ID: sdk.ThumbnailCapability,
			Action: sdk.ThumbnailCapability, Types: kindIDs})
		return plugin
	}
	return []Package{
		comparison(module("class-diagrams", "Class Diagrams", []sdk.ResourceType{
			{ID: "class", Label: "Mermaid Class Diagram", Extensions: []string{".mmd", ".mermaid"}, Header: "class", Renderer: "mermaid", Icon: "resource-icons/class.svg"},
		}, "inspect"), "class"),
		module("mind-maps", "Mind Maps", []sdk.ResourceType{
			{ID: "mindmap", Label: "Mermaid Mind Map", Extensions: []string{".mmd", ".mermaid"}, Header: "mindmap", Renderer: "mermaid", Icon: "resource-icons/mindmap.svg"},
		}, "inspect"),
		explorerPackage(),
		comparison(module("artboards", "Artboards", []sdk.ResourceType{
			{ID: "artboard", Label: "UI Preview", Extensions: []string{".uipreview"}, Renderer: "uipreview", Icon: "resource-icons/artboard.svg"},
			{ID: "svg", Label: "SVG", Extensions: []string{".svg"}, Renderer: "svg", Icon: "resource-icons/svg.svg"},
		}, "inspect"), "artboard"),
		thumbnailProvider(comparison(module("image-thumbnails", "Image Thumbnails", []sdk.ResourceType{
			{ID: "image", Label: "Image", Extensions: []string{".jpeg", ".jpg", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff"}, Renderer: "image", Icon: "resource-icons/image.svg"},
			{ID: "image.ico", Label: "ICO icon", Extensions: []string{".ico"}, Renderer: "image", Icon: "resource-icons/ico.svg"},
		}, "inspect"), "image", "image.ico"), "image", "image.ico"),
		thumbnailProvider(module("production-media", "Production Media", []sdk.ResourceType{
			{ID: "media.photoshop", Label: "Photoshop artwork", Extensions: []string{".psd"}, Icon: "resource-icons/media/artwork.svg"},
			{ID: "media.texture", Label: "Texture", Extensions: []string{".tga", ".dds"}, Icon: "resource-icons/media/texture.svg"},
			{ID: "media.hdr", Label: "HDR image", Extensions: []string{".exr", ".hdr"}, Icon: "resource-icons/media/hdr.svg"},
			{ID: "media.audio", Label: "Audio", Extensions: []string{".wav", ".aif", ".aiff", ".mp3", ".flac", ".ogg", ".opus", ".m4a", ".aac"}, Icon: "resource-icons/media/audio.svg"},
			{ID: "media.video", Label: "Video", Extensions: []string{".mp4", ".mov", ".webm", ".mkv", ".avi"}, Icon: "resource-icons/media/video.svg"},
		}), "media.photoshop", "media.texture", "media.hdr", "media.audio", "media.video"),
		module("unity", "Unity", unityBuiltinTypes(), "inspect"),
		module("dcc", "DCC", []sdk.ResourceType{
			{ID: "blender", Label: "Blender Scene", Extensions: []string{".blend"}, Icon: "resource-icons/dcc/blender.svg"},
			{ID: "fbx", Label: "FBX Scene", Extensions: []string{".fbx"}, Icon: "resource-icons/dcc/fbx.svg"},
			{ID: "usd", Label: "USD Stage", Extensions: []string{".usd", ".usda", ".usdc", ".usdz"}, Icon: "resource-icons/dcc/usd.svg"},
		}, "inspect"),
	}
}

func classify(packages []Package, source string, project func() bool) library.FileType {
	return classifyResource(packages, source, project, func() string {
		file, err := os.Open(source)
		if err != nil {
			return ""
		}
		defer file.Close()
		return documents.Header(file)
	})
}

func classifyResource(packages []Package, source string, project func() bool, read func() string) library.FileType {
	suffix := strings.ToLower(filepath.Ext(source))
	header := ""
	readHeader := false
	for _, plugin := range packages {
		if !plugin.Enabled {
			continue
		}
		for _, kind := range plugin.Types {
			if !slices.Contains(kind.Extensions, suffix) {
				continue
			}
			if plugin.Builtin && plugin.ID == "unity" && unityProjectRequired(kind.ID) && (project == nil || !project()) {
				continue
			}
			if kind.Header != "" {
				if !readHeader {
					readHeader = true
					header = read()
				}
				if kind.Header != header {
					continue
				}
			}
			return library.FileType{ID: kind.ID, Label: kind.Label, Provider: plugin.ID}
		}
	}
	return library.UnregisteredType(source)
}

func platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

func validID(id string) bool {
	return len(id) > 0 && len(id) <= 96 &&
		strings.IndexFunc(id, func(char rune) bool {
			return !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '-')
		}) < 0
}

func manifestFromArchive(archive *zip.Reader) (sdk.Manifest, error) {
	file, err := archive.Open("manifest.json")
	if err != nil {
		return sdk.Manifest{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	decoder.DisallowUnknownFields()
	var manifest sdk.Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return sdk.Manifest{}, err
	}
	if !validID(manifest.ID) || strings.TrimSpace(manifest.Name) == "" ||
		!library.ValidName(manifest.Version) || manifest.Protocol != sdk.ProtocolVersion ||
		len(manifest.Actions) == 0 {
		return sdk.Manifest{}, errors.New("plugin manifest is missing a supported ID, version, protocol, or action")
	}
	executable := manifest.Executables[platform()]
	if !safeZIPPath(executable) {
		return sdk.Manifest{}, errors.New("package has no executable for this platform")
	}
	for _, action := range manifest.Actions {
		if strings.ContainsAny(action, "/\\") || strings.IndexFunc(action, unicode.IsSpace) >= 0 || action == "" {
			return sdk.Manifest{}, errors.New("plugin action names must be identifiers")
		}
	}
	typeIcons := make(map[string]string)
	for _, kind := range manifest.Types {
		if !validID(kind.ID) || strings.TrimSpace(kind.Label) == "" ||
			kind.Header != "" && kind.Header != "class" && kind.Header != "mindmap" {
			return sdk.Manifest{}, errors.New("plugin type is invalid")
		}
		if kind.Renderer != "" && kind.Renderer != "image" && kind.Renderer != "mermaid" && kind.Renderer != "svg" {
			return sdk.Manifest{}, errors.New("plugin declares an unsupported renderer")
		}
		if previous, found := typeIcons[kind.ID]; found && (previous != "" || kind.Icon != "") {
			return sdk.Manifest{}, fmt.Errorf("resource type %q has ambiguous icon declarations", kind.ID)
		}
		typeIcons[kind.ID] = kind.Icon
	}
	identities := make(map[string]bool)
	for _, contribution := range manifest.Views {
		if !validID(contribution.ID) || identities[contribution.ID] || contribution.Label == "" ||
			contribution.Kind != "collection" && contribution.Kind != "repository" {
			return sdk.Manifest{}, errors.New("plugin view contribution is invalid")
		}
		if contribution.QueryAction != "" || contribution.Kind == "collection" && len(contribution.TypeIDs) != 1 {
			return sdk.Manifest{}, errors.New("collections require one registered type and use the shared catalog query")
		}
		for _, typeID := range contribution.TypeIDs {
			if !slices.ContainsFunc(manifest.Types, func(kind sdk.ResourceType) bool { return kind.ID == typeID }) {
				return sdk.Manifest{}, errors.New("view refers to an unregistered resource type")
			}
		}
		identities[contribution.ID] = true
	}
	for _, capability := range manifest.Capabilities {
		if capability.ID == "" || !slices.Contains(manifest.Actions, capability.Action) {
			return sdk.Manifest{}, errors.New("plugin capability has no declared action")
		}
		if capability.PlanAction != "" && (capability.ID != sdk.ThumbnailCapability ||
			!slices.Contains(manifest.Actions, capability.PlanAction) || capability.Action == capability.PlanAction) {
			return sdk.Manifest{}, errors.New("thumbnail capability must declare a separate planning action")
		}

	}
	if manifest.ID == "git" {
		if !slices.ContainsFunc(manifest.Views, func(view sdk.UIContribution) bool { return view.Kind == "repository" }) {
			return sdk.Manifest{}, errors.New("Git requires a repository view contribution")
		}
		for _, action := range sdk.GitWorkerActions() {
			if !slices.Contains(manifest.Actions, action) {
				return sdk.Manifest{}, fmt.Errorf("Git package lacks the required %q action", action)
			}
		}
	}
	found := false
	var total uint64
	for _, item := range archive.File {
		if !safeZIPPath(strings.TrimSuffix(item.Name, "/")) || item.Mode()&os.ModeSymlink != 0 {
			return sdk.Manifest{}, fmt.Errorf("invalid package entry %q", item.Name)
		}
		if item.UncompressedSize64 > packageLimit-total {
			return sdk.Manifest{}, errors.New("plugin package exceeds the allowed size")
		}
		total += item.UncompressedSize64
		found = found || item.Name == executable && item.Mode().IsRegular()
	}
	if !found {
		return sdk.Manifest{}, errors.New("plugin executable is missing")
	}
	return manifest, nil
}

func safeZIPPath(value string) bool {
	return value != "" && !strings.Contains(value, "\\") && path.Clean(value) == value &&
		value != "." && filepath.IsLocal(filepath.FromSlash(value))
}
