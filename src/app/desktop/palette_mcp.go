package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type paletteListInput struct {
	Mode   string `json:"mode,omitempty" jsonschema:"light or dark, omit for both"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty" jsonschema:"1 to 66 profiles, defaults to 66"`
}

type paletteListItem struct {
	preferences.PaletteProfile
	Builtin bool `json:"builtin"`
}

type paletteDisplay struct {
	Revision      string `json:"revision"`
	Theme         string `json:"theme"`
	EffectiveMode string `json:"effective_mode"`
}

type paletteListResult struct {
	paletteDisplay
	LightID    string            `json:"light_palette_id"`
	DarkID     string            `json:"dark_palette_id"`
	Profiles   []paletteListItem `json:"profiles"`
	NextOffset int               `json:"next_offset,omitempty"`
}

type resolvedPalette struct {
	ID     string            `json:"id"`
	Colors map[string]string `json:"colors"`
}

type paletteResult struct {
	paletteDisplay
	Light resolvedPalette `json:"light"`
	Dark  resolvedPalette `json:"dark"`
}

type paletteSelectInput struct {
	Mode     string `json:"mode" jsonschema:"light or dark"`
	ID       string `json:"id"`
	Expected string `json:"expected_revision"`
}

type paletteSelectResult struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type paletteDraftInput struct {
	Version   int                     `json:"schema_version"`
	Name      string                  `json:"name"`
	Mode      string                  `json:"mode"`
	Tone      preferences.PaletteTone `json:"tone"`
	Lightness map[string]float64      `json:"lightness"`
}

func (draft paletteDraftInput) profile() preferences.PaletteProfile {
	return preferences.PaletteProfile{Version: draft.Version, Name: draft.Name, Mode: draft.Mode,
		Tone: draft.Tone, Lightness: draft.Lightness}
}

type palettePreviewInput struct {
	Draft paletteDraftInput `json:"draft"`
}

type palettePreviewResult struct {
	Valid     bool                          `json:"valid"`
	NameValid bool                          `json:"name_valid"`
	Colors    map[string]string             `json:"colors"`
	Failures  []preferences.PaletteContrast `json:"failures"`
}

type paletteSaveInput struct {
	Draft    paletteDraftInput `json:"draft"`
	ID       string            `json:"id,omitempty"`
	Expected string            `json:"expected_revision"`
}

type paletteRemoveInput struct {
	ID       string `json:"id"`
	Expected string `json:"expected_revision"`
}

func paletteDraftSchema(save bool) map[string]any {
	roles := preferences.PaletteRoleNames()
	lightness := make(map[string]any, len(roles))
	for _, role := range roles {
		lightness[role] = map[string]any{"type": "number", "minimum": 0, "maximum": 1}
	}
	properties := map[string]any{
		"draft": map[string]any{"type": "object", "additionalProperties": false,
			"required": []string{"schema_version", "name", "mode", "tone", "lightness"},
			"properties": map[string]any{
				"schema_version": map[string]any{"type": "integer", "const": 1},
				"name":           map[string]any{"type": "string", "minLength": 1, "maxLength": 80},
				"mode":           map[string]any{"type": "string", "enum": []string{"light", "dark"}},
				"tone": map[string]any{"type": "object", "additionalProperties": false,
					"required": []string{"hue", "saturation"}, "properties": map[string]any{
						"hue":        map[string]any{"type": "number", "minimum": 0, "maximum": 360},
						"saturation": map[string]any{"type": "number", "minimum": 0, "maximum": float64(float32(0.2))},
					}},
				"lightness": map[string]any{"type": "object", "additionalProperties": false,
					"required": roles, "properties": lightness},
			}},
	}
	required := []string{"draft"}
	if save {
		properties["id"] = map[string]any{"type": "string", "minLength": 2, "maxLength": 96}
		properties["expected_revision"] = map[string]any{"type": "string", "pattern": "^[0-9]{1,20}$"}
		required = append(required, "expected_revision")
	}
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func (d *Desktop) paletteDisplay() paletteDisplay {
	return paletteDisplay{Revision: strconv.FormatUint(d.palettes.values.Revision, 10), Theme: d.pluginUI.settings.values.Theme,
		EffectiveMode: d.palette(mygo.Theme.IsDark()).Mode}
}

func paletteResponse(palette preferences.Palette) resolvedPalette {
	colors := make(map[string]string, len(palette.Colors))
	for i, name := range preferences.PaletteRoleNames() {
		colors[name] = fmt.Sprintf("#%06X", palette.Colors[i])
	}
	return resolvedPalette{ID: palette.ID, Colors: colors}
}

func (d *Desktop) registerPaletteTools(server *mcp.Server, session *library.Session, administration bool) {
	const prefix = "gasset.framework.theme."
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "list", Description: "List saved desktop color profiles and the selections for each appearance mode."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input paletteListInput) (*mcp.CallToolResult, paletteListResult, error) {
			result, err := invokeDiagramView(ctx, d, session, func(complete func(paletteListResult, error)) {
				if input.Mode != "" && input.Mode != "light" && input.Mode != "dark" || input.Offset < 0 || input.Limit < 0 || input.Limit > 66 {
					complete(paletteListResult{}, errors.New("invalid color profile mode or page"))
					return
				}
				var rows []paletteListItem
				for _, builtin := range []preferences.PaletteProfile{preferences.DefaultPaletteProfile(false), preferences.DefaultPaletteProfile(true)} {
					if input.Mode == "" || builtin.Mode == input.Mode {
						rows = append(rows, paletteListItem{PaletteProfile: builtin, Builtin: true})
					}
				}
				for _, profile := range d.palettes.values.Profiles {
					if input.Mode == "" || profile.Mode == input.Mode {
						rows = append(rows, paletteListItem{PaletteProfile: profile})
					}
				}
				lower := min(input.Offset, len(rows))
				limit := input.Limit
				if limit == 0 {
					limit = 66
				}
				upper := min(lower+limit, len(rows))
				result := paletteListResult{paletteDisplay: d.paletteDisplay(), LightID: d.palette(false).ID, DarkID: d.palette(true).ID,
					Profiles: append([]paletteListItem{}, rows[lower:upper]...)}
				if upper < len(rows) {
					result.NextOffset = upper
				}
				complete(result, nil)
			})
			return nil, result, err
		})
	read := func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, paletteResult, error) {
		result, err := invokeDiagramView(ctx, d, session, func(complete func(paletteResult, error)) {
			complete(paletteResult{paletteDisplay: d.paletteDisplay(), Light: paletteResponse(d.palette(false)),
				Dark: paletteResponse(d.palette(true))}, nil)
		})
		return nil, result, err
	}
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "palette", Description: "Read resolved desktop light and dark color roles."}, read)
	mcp.AddTool(server, &mcp.Tool{Name: "gasset.framework.view.theme_palette", Description: "Read the desktop color roles used by this workspace."}, read)
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "preview", Description: "Resolve a draft color profile and report contrast and name checks.", InputSchema: paletteDraftSchema(false)},
		func(ctx context.Context, _ *mcp.CallToolRequest, input palettePreviewInput) (*mcp.CallToolResult, palettePreviewResult, error) {
			if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
				return nil, palettePreviewResult{}, err
			}
			preview, err := preferences.PreviewPalette(input.Draft.profile())
			if err != nil {
				return nil, palettePreviewResult{}, err
			}
			return nil, palettePreviewResult{Valid: preview.Valid, NameValid: preview.NameValid,
				Colors: paletteResponse(preview.Palette).Colors, Failures: preview.Failures}, nil
		})
	if !administration {
		return
	}
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "select", Description: "Select a saved desktop color profile at the expected revision."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input paletteSelectInput) (*mcp.CallToolResult, paletteSelectResult, error) {
			expected, err := strconv.ParseUint(input.Expected, 10, 64)
			if err != nil {
				return nil, paletteSelectResult{}, errors.New("expected a decimal color profile revision")
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(paletteSelectResult, error)) {
				d.selectPalette(ctx, input.Mode, input.ID, expected, func(err error) {
					complete(paletteSelectResult{ID: input.ID, Revision: strconv.FormatUint(d.palettes.values.Revision, 10)}, err)
				})
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "save", Description: "Save and select a custom color profile at the expected revision.", InputSchema: paletteDraftSchema(true)},
		func(ctx context.Context, _ *mcp.CallToolRequest, input paletteSaveInput) (*mcp.CallToolResult, paletteSelectResult, error) {
			expected, err := strconv.ParseUint(input.Expected, 10, 64)
			if err != nil {
				return nil, paletteSelectResult{}, errors.New("expected a decimal color profile revision")
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(paletteSelectResult, error)) {
				d.savePaletteProfile(ctx, input.Draft.profile(), input.ID, expected, func(id string, err error) {
					complete(paletteSelectResult{ID: id, Revision: strconv.FormatUint(d.palettes.values.Revision, 10)}, err)
				})
			})
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: prefix + "remove", Description: "Remove a custom profile at the expected revision and restore its mode's default if selected."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input paletteRemoveInput) (*mcp.CallToolResult, paletteSelectResult, error) {
			expected, err := strconv.ParseUint(input.Expected, 10, 64)
			if err != nil {
				return nil, paletteSelectResult{}, errors.New("expected a decimal color profile revision")
			}
			result, err := invokeDiagramView(ctx, d, session, func(complete func(paletteSelectResult, error)) {
				d.removePaletteProfile(ctx, input.ID, expected, func(err error) {
					complete(paletteSelectResult{ID: input.ID, Revision: strconv.FormatUint(d.palettes.values.Revision, 10)}, err)
				})
			})
			return nil, result, err
		})
}
