package plugins

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

var ErrExtensionTypesChanged = errors.New("file type registrations changed during extension discovery")

type FileExtensionType struct {
	TypeID     string   `json:"type_id"`
	Label      string   `json:"label"`
	Extensions []string `json:"extensions"`
}

type FileExtensionGroup struct {
	PluginID string              `json:"plugin_id"`
	Label    string              `json:"label"`
	Types    []FileExtensionType `json:"types"`
}

type FileExtensionOptions struct {
	Groups          []FileExtensionGroup `json:"groups"`
	Unregistered    []string             `json:"unregistered"`
	TypesRevision   string               `json:"types_revision"`
	CatalogRevision int64                `json:"catalog_revision"`
	Complete        bool                 `json:"complete"`
	Limited         bool                 `json:"limited"`
}

func (h *Host) FileExtensionOptions(ctx context.Context, session *library.Session, scope library.Query, search string, permitsPath func(string) bool) (FileExtensionOptions, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(session.Context, cancel)
	defer stop()
	search = strings.TrimSpace(search)
	if len(search) > 4096 {
		return FileExtensionOptions{}, errors.New("extension search exceeds 4096 bytes")
	}
	snapshot := h.Snapshot()
	registered := make(map[string]bool)
	for _, plugin := range snapshot.Packages {
		if plugin.Active() {
			for _, kind := range plugin.Types {
				for _, extension := range kind.Extensions {
					if registeredExtension(extension) {
						registered[strings.ToLower(extension)] = true
					}
				}
			}
		}
	}
	scope.Roots = make([]string, 0, len(session.Workspace.Roots))
	for _, root := range session.Workspace.Roots {
		scope.Roots = append(scope.Roots, root.ID)
	}
	var indexed library.IndexedExtensions
	if len(scope.Roots) != 0 {
		var err error
		indexed, err = session.Catalog.FileExtensions(ctx, scope, slices.Collect(maps.Keys(registered)), search, permitsPath)
		if err != nil {
			return FileExtensionOptions{}, err
		}
	}
	result := FileExtensionOptions{
		Groups: []FileExtensionGroup{}, Unregistered: []string{}, TypesRevision: snapshot.Revision,
		CatalogRevision: indexed.Revision, Limited: indexed.Limited,
	}
	remaining := library.ExtensionOptionBudget
	admit := func(bytes int) bool {
		cost := 64 + 6*bytes
		if cost > remaining {
			result.Limited = true
			return false
		}
		remaining -= cost
		return true
	}
	variants := make(map[string][]string)
	var unregistered []string
	for _, extension := range indexed.Values {
		folded := strings.ToLower(extension)
		if registered[folded] {
			variants[folded] = append(variants[folded], extension)
		} else {
			unregistered = append(unregistered, extension)
		}
	}
	slices.SortFunc(snapshot.Packages, func(a, b Package) int { return strings.Compare(a.ID, b.ID) })
	for _, plugin := range snapshot.Packages {
		if !plugin.Active() {
			continue
		}
		group := FileExtensionGroup{PluginID: plugin.ID, Label: plugin.Name}
		slices.SortFunc(plugin.Types, func(a, b sdk.ResourceType) int { return strings.Compare(a.ID, b.ID) })
		for _, kind := range plugin.Types {
			var options []string
			for _, extension := range kind.Extensions {
				if !registeredExtension(extension) {
					continue
				}
				if strings.Contains(extension, search) {
					options = append(options, extension)
				}
				options = append(options, variants[strings.ToLower(extension)]...)
			}
			slices.Sort(options)
			var extensions []string
			for _, option := range slices.Compact(options) {
				if admit(len(option) + len(plugin.ID) + len(plugin.Name) + len(kind.ID) + len(kind.Label)) {
					extensions = append(extensions, option)
				}
			}
			if len(extensions) != 0 {
				group.Types = append(group.Types, FileExtensionType{TypeID: kind.ID, Label: kind.Label, Extensions: extensions})
			}
		}
		if len(group.Types) != 0 {
			result.Groups = append(result.Groups, group)
		}
	}
	for _, extension := range unregistered {
		if admit(len(extension)) {
			result.Unregistered = append(result.Unregistered, extension)
		}
	}
	if h.Revision() != snapshot.Revision {
		return FileExtensionOptions{}, ErrExtensionTypesChanged
	}
	result.Complete = indexed.Complete && !session.Status().Running && !result.Limited
	return result, ctx.Err()
}

func registeredExtension(extension string) bool {
	return strings.HasPrefix(extension, ".") && utf8.ValidString(extension) && !strings.ContainsAny(extension, "/\x00")
}
