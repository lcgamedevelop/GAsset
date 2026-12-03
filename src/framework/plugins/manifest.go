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

var errPackageTarget = errors.New("package has no executable for this platform")
var errPackageProtocol = errors.New("plugin manifest uses an unsupported protocol")

type Package struct {
	sdk.Manifest
	Builtin        bool
	Enabled        bool
	Source         string
	InstallationID string
	Generation     string
	BundleDigest   string        `json:",omitempty"`
	RenderDigest   string        `json:",omitempty"`
	Displaced      bool          `json:",omitempty"`
	Problem        StartupReason `json:",omitempty"`
	paused         bool
	resourceIcons  map[string]media.IconArtwork
	locales        map[string]map[string]string
	icon           media.IconArtwork
}

func (pkg Package) Active() bool {
	return pkg.Enabled && !pkg.paused && !pkg.Displaced && pkg.Problem == ""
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
		if !plugin.Active() {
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
	return len(id) > 0 && len(id) <= 96 && !strings.HasPrefix(id, ".") && !strings.HasSuffix(id, ".") &&
		!strings.Contains(id, "..") &&
		strings.IndexFunc(id, func(char rune) bool {
			return !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '-' || char == '.')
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
	if !validID(manifest.ID) || strings.TrimSpace(manifest.Name) == "" || !library.ValidName(manifest.Version) {
		return sdk.Manifest{}, errors.New("plugin manifest is missing a supported ID or version")
	}
	if manifest.Protocol != sdk.ProtocolVersion {
		return sdk.Manifest{}, errPackageProtocol
	}
	executable := manifest.Executables[platform()]
	if !safeZIPPath(executable) {
		return sdk.Manifest{}, errPackageTarget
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
		if kind.Renderer != "" && kind.Renderer != "image" && kind.Renderer != "mermaid" && kind.Renderer != "svg" && kind.Renderer != "uipreview" {
			return sdk.Manifest{}, errors.New("plugin declares an unsupported renderer")
		}
		if previous, found := typeIcons[kind.ID]; found && (previous != "" || kind.Icon != "") {
			return sdk.Manifest{}, fmt.Errorf("resource type %q has ambiguous icon declarations", kind.ID)
		}
		typeIcons[kind.ID] = kind.Icon
	}
	identities := make(map[string]bool)
	navigation := false
	for _, contribution := range manifest.Views {
		if !validID(contribution.ID) || identities[contribution.ID] || contribution.Label == "" ||
			contribution.Kind != "collection" && contribution.Kind != "repository" && contribution.Kind != "files" {
			return sdk.Manifest{}, errors.New("plugin view contribution is invalid")
		}
		if contribution.QueryAction != "" || contribution.Kind == "collection" && len(contribution.TypeIDs) != 1 {
			return sdk.Manifest{}, errors.New("collections require one registered type and use the shared catalog query")
		}
		if contribution.Navigation {
			if navigation {
				return sdk.Manifest{}, errors.New("plugin declares multiple workspace navigation entries")
			}
			navigation = true
		}
		for _, typeID := range contribution.TypeIDs {
			if !slices.ContainsFunc(manifest.Types, func(kind sdk.ResourceType) bool { return kind.ID == typeID }) {
				return sdk.Manifest{}, errors.New("view refers to an unregistered resource type")
			}
		}
		identities[contribution.ID] = true
	}
	if err := validateDeclarations(manifest, identities); err != nil {
		return sdk.Manifest{}, err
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
	files := make(map[string]bool, len(archive.File))
	var total uint64
	for _, item := range archive.File {
		name := strings.TrimSuffix(item.Name, "/")
		if _, duplicate := files[name]; duplicate || !safeZIPPath(name) || !item.Mode().IsRegular() && !item.Mode().IsDir() {
			return sdk.Manifest{}, fmt.Errorf("invalid package entry %q", item.Name)
		}
		if item.UncompressedSize64 > packageLimit-total {
			return sdk.Manifest{}, errors.New("plugin package exceeds the allowed size")
		}
		total += item.UncompressedSize64
		files[name] = item.Mode().IsRegular()
	}
	if !files[executable] {
		return sdk.Manifest{}, errors.New("plugin executable is missing")
	}
	for _, name := range manifest.RuntimeFiles {
		if !files[name] {
			return sdk.Manifest{}, fmt.Errorf("plugin runtime file %q is missing", name)
		}
	}
	return manifest, nil
}

func validateDeclarations(manifest sdk.Manifest, identities map[string]bool) error {
	for _, command := range manifest.Commands {
		private := slices.ContainsFunc(manifest.Capabilities, func(capability sdk.Capability) bool {
			return command.Action == capability.Action || command.Action == capability.PlanAction
		})
		if !validID(command.ID) || strings.Contains(command.ID, ".") || identities[command.ID] ||
			!slices.Contains(manifest.Actions, command.Action) || private {
			return errors.New("invalid public plugin command")
		}
		identities[command.ID] = true
	}
	seenEvents := make(map[string]bool)
	for _, subscription := range manifest.Subscriptions {
		if subscription.Event != sdk.EventCatalogChanged || seenEvents[subscription.Event] || !slices.Contains(manifest.Actions, subscription.Action) ||
			slices.ContainsFunc(manifest.Commands, func(command sdk.Command) bool { return command.Action == subscription.Action }) {
			return errors.New("invalid plugin event subscription")
		}
		seenEvents[subscription.Event] = true
	}
	for _, settings := range manifest.Settings {
		if !validID(settings.ID) || strings.Contains(settings.ID, ".") || settings.Label == "" || identities[settings.ID] ||
			settings.Kind != "unity" && settings.Kind != "thumbnail-formats" {
			return errors.New("invalid plugin settings page")
		}
		identities[settings.ID] = true
	}
	return nil
}

func safeZIPPath(value string) bool {
	return value != "" && !strings.Contains(value, "\\") && path.Clean(value) == value &&
		value != "." && filepath.IsLocal(filepath.FromSlash(value))
}
