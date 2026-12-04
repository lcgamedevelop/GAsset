// Package artboard reads the version-one UI Preview document format.
package artboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/preferences"
)

const (
	SourceLimit   = 192 << 10
	maxSize       = 16384
	maxCoordinate = 100000
	maxScreens    = 64
	maxLayers     = 1024
)

type Canvas struct {
	Screens []Screen `json:"screens"`
}

type Screen struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Layers []Layer `json:"layers"`
}

type Asset struct {
	Root string `json:"root_id,omitempty"`
	Path string `json:"path"`
}

type NineSlice struct {
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Right  float64 `json:"right"`
	Bottom float64 `json:"bottom"`
	Scale  float64 `json:"scale"`
}

type Layer struct {
	Kind       string     `json:"kind"`
	ID         string     `json:"id"`
	X          float64    `json:"x"`
	Y          float64    `json:"y"`
	Width      float64    `json:"width"`
	Height     float64    `json:"height"`
	Opacity    float64    `json:"opacity"`
	Color      string     `json:"color,omitempty"`
	Radius     float64    `json:"radius,omitempty"`
	Asset      Asset      `json:"asset,omitzero"`
	Fit        string     `json:"fit,omitempty"`
	Slice      *NineSlice `json:"slice,omitempty"`
	Tint       string     `json:"tint,omitempty"`
	Icon       string     `json:"icon,omitempty"`
	Text       string     `json:"text,omitempty"`
	Font       string     `json:"font_role,omitempty"`
	FontSize   float64    `json:"font_size,omitempty"`
	FontWeight string     `json:"font_weight,omitempty"`
	Align      string     `json:"alignment,omitempty"`
	line       int
}

type token struct {
	value  string
	column int
}

type Diagnostic struct {
	Line, Column int
	Message      string
}

func (d Diagnostic) Error() string {
	return fmt.Sprintf("line %d, column %d: %s", d.Line, d.Column, d.Message)
}

func invalid(t token, message string) Diagnostic {
	return Diagnostic{Column: max(t.column, 1), Message: message}
}

var (
	identifier   = regexp.MustCompile(`(?i)^[a-z0-9_][a-z0-9_.-]{0,127}$`)
	literalColor = regexp.MustCompile(`(?i)^#[0-9a-f]{6}(?:[0-9a-f]{2})?$`)
	decimal      = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?$`)
)

func Parse(reader io.Reader) (Canvas, error) {
	data, err := io.ReadAll(io.LimitReader(reader, SourceLimit+1))
	if err != nil {
		return Canvas{}, err
	}
	if len(data) > SourceLimit {
		return Canvas{}, invalid(token{}, "preview source exceeds 192 KiB")
	}
	if !utf8.Valid(data) {
		return Canvas{}, invalid(token{}, "preview source must be UTF-8")
	}
	source := strings.TrimPrefix(string(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))), "\ufeff")
	source = strings.ReplaceAll(source, "\r", "\n")
	var canvas Canvas
	var current *Screen
	screenIDs := make(map[string]bool)
	layerIDs := make(map[string]bool)
	header := false
	layerCount := 0
	for index, line := range strings.Split(source, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !header {
			if trimmed != "preview 1" {
				return Canvas{}, Diagnostic{Line: index + 1, Column: 1, Message: "expected preview 1"}
			}
			header = true
			continue
		}
		tokens, err := tokenize(line)
		if err != nil {
			return Canvas{}, atLine(index+1, err)
		}
		if tokens[0].column == 1 {
			next, err := parseScreen(tokens)
			if err != nil {
				return Canvas{}, atLine(index+1, err)
			}
			if screenIDs[next.ID] {
				return Canvas{}, atLine(index+1, invalid(tokens[1], "repeated screen ID "+next.ID))
			}
			if len(canvas.Screens) == maxScreens {
				return Canvas{}, atLine(index+1, invalid(tokens[0], "too many screens"))
			}
			screenIDs[next.ID] = true
			canvas.Screens = append(canvas.Screens, next)
			current = &canvas.Screens[len(canvas.Screens)-1]
			clear(layerIDs)
			continue
		}
		if current == nil {
			return Canvas{}, atLine(index+1, invalid(tokens[0], "declare a screen before its elements"))
		}
		layer, err := parseLayer(tokens)
		if err != nil {
			return Canvas{}, atLine(index+1, err)
		}
		layer.line = index + 1
		if layerIDs[layer.ID] {
			return Canvas{}, atLine(index+1, invalid(tokens[1], "repeated element ID "+layer.ID))
		}
		if layerCount == maxLayers {
			return Canvas{}, atLine(index+1, invalid(tokens[0], "too many elements"))
		}
		layerIDs[layer.ID] = true
		layerCount++
		current.Layers = append(current.Layers, layer)
	}
	if !header {
		return Canvas{}, Diagnostic{Line: 1, Column: 1, Message: "expected preview 1"}
	}
	return canvas, nil
}

func atLine(line int, err error) error {
	if problem, ok := err.(Diagnostic); ok {
		problem.Line = line
		return problem
	}
	return err
}

func tokenize(line string) ([]token, error) {
	var tokens []token
	start := -1
	inQuote, escape := false, false
	for index, ch := range line {
		if !inQuote && unicode.IsSpace(ch) {
			if start >= 0 {
				tokens = append(tokens, token{line[start:index], start + 1})
				start = -1
			}
			continue
		}
		if start < 0 {
			start = index
		}
		if escape {
			escape = false
		} else if inQuote && ch == '\\' {
			escape = true
		} else if ch == '"' {
			inQuote = !inQuote
		}
	}
	if inQuote {
		return nil, invalid(token{column: start + 1}, "unclosed quoted string")
	}
	if start >= 0 {
		tokens = append(tokens, token{line[start:], start + 1})
	}
	return tokens, nil
}

func quoted(t token, field string, limit int) (string, error) {
	var value string
	if !strings.HasPrefix(t.value, `"`) || json.Unmarshal([]byte(t.value), &value) != nil ||
		strings.ContainsRune(value, '\x00') || len(utf16.Encode([]rune(value))) > limit {
		return "", invalid(t, "invalid quoted "+field)
	}
	return value, nil
}

func positional(tokens []token, index int) token {
	if index < len(tokens) {
		return tokens[index]
	}
	return token{}
}

func attributes(tokens []token, allowed ...string) (map[string]token, error) {
	fields := make(map[string]token, len(tokens))
	for _, t := range tokens {
		name, value, ok := strings.Cut(t.value, "=")
		if _, repeated := fields[name]; !ok || repeated || !slices.Contains(allowed, name) {
			return nil, invalid(t, "unknown or repeated attribute "+t.value)
		}
		fields[name] = token{value, t.column + len(name) + 1}
	}
	return fields, nil
}

func numbers(t token, field, sep string, count int) ([]float64, error) {
	parts := strings.Split(t.value, sep)
	if len(parts) != count {
		return nil, invalid(t, "invalid "+field)
	}
	values := make([]float64, count)
	for index, part := range parts {
		value, err := strconv.ParseFloat(part, 64)
		if !decimal.MatchString(part) || err != nil || math.Abs(value) > maxCoordinate {
			return nil, invalid(t, "invalid "+field)
		}
		values[index] = value
	}
	return values, nil
}

func num(t token, field string, from, to, fallback float64) (float64, error) {
	if t.column == 0 && !math.IsNaN(fallback) {
		return fallback, nil
	}
	values, err := numbers(t, field, ",", 1)
	if err != nil {
		return 0, err
	}
	if values[0] < from || values[0] > to {
		return 0, invalid(t, "out of range: "+field)
	}
	return values[0], nil
}

func choose(t token, field string, options ...string) (string, error) {
	if t.column == 0 {
		return options[0], nil
	}
	if !slices.Contains(options, t.value) {
		return "", invalid(t, "invalid "+field)
	}
	return t.value, nil
}

func readColor(t token, fallback string) (string, error) {
	if t.column == 0 && fallback != "" {
		return fallback, nil
	}
	if role, ok := strings.CutPrefix(t.value, "role:"); ok {
		if _, known := preferences.PaletteRole(role); known {
			return t.value, nil
		}
	}
	if literalColor.MatchString(t.value) {
		return strings.ToUpper(t.value), nil
	}
	return "", invalid(t, "invalid color")
}

func asset(file, root token) (Asset, error) {
	relative, err := quoted(file, "resource path", 1024)
	if err != nil {
		return Asset{}, err
	}
	if relative == "" || strings.ContainsAny(relative, "\\:") || strings.IndexFunc(relative, func(r rune) bool { return r < 32 }) >= 0 {
		return Asset{}, invalid(file, "expected a mount-relative path")
	}
	for part := range strings.SplitSeq(relative, "/") {
		if part == "" || part == "." || part == ".." {
			return Asset{}, invalid(file, "expected a mount-relative path")
		}
	}
	var rootID string
	if root.column != 0 {
		rootID, err = quoted(root, "mount root", 128)
		if err != nil {
			return Asset{}, err
		}
		if !identifier.MatchString(rootID) {
			return Asset{}, invalid(root, "invalid mount root")
		}
	}
	return Asset{Root: rootID, Path: relative}, nil
}

func readDimensions(t token, width, height float64) error {
	if width <= 0 || height <= 0 || width > maxSize || height > maxSize {
		return invalid(t, "width and height must be positive and no greater than 16384")
	}
	return nil
}

func parseScreen(tokens []token) (Screen, error) {
	if tokens[0].value != "screen" {
		return Screen{}, invalid(tokens[0], "expected a screen declaration")
	}
	id := positional(tokens, 1)
	if !identifier.MatchString(id.value) {
		return Screen{}, invalid(id, "invalid screen ID")
	}
	title := positional(tokens, 2)
	name, err := quoted(title, "screen name", 256)
	if err != nil {
		return Screen{}, err
	}
	if strings.TrimSpace(name) == "" {
		return Screen{}, invalid(title, "screen name is empty")
	}
	fields, err := attributes(tokens[3:], "size", "at")
	if err != nil {
		return Screen{}, err
	}
	size, err := numbers(fields["size"], "screen size", "x", 2)
	if err != nil {
		return Screen{}, err
	}
	if err = readDimensions(fields["size"], size[0], size[1]); err != nil {
		return Screen{}, err
	}
	at, err := numbers(fields["at"], "canvas position", ",", 2)
	if err != nil {
		return Screen{}, err
	}
	return Screen{ID: id.value, Name: name, X: at[0], Y: at[1], Width: size[0], Height: size[1]}, nil
}

func parseLayer(tokens []token) (Layer, error) {
	id := positional(tokens, 1)
	if !identifier.MatchString(id.value) {
		return Layer{}, invalid(id, "invalid element ID")
	}
	layer := Layer{Kind: tokens[0].value, ID: id.value}
	keys := []string{"rect", "opacity"}
	switch layer.Kind {
	case "rect":
		keys = append(keys, "fill", "radius")
	case "image":
		keys = append(keys, "src", "root", "fit", "slice", "sliceScale", "tint")
	case "icon":
		keys = append(keys, "name", "color")
	case "text":
		keys = append(keys, "value", "font", "fontRoot", "fontRole", "fontSize", "fontWeight", "color", "alignment")
	default:
		return Layer{}, invalid(tokens[0], "unknown element "+layer.Kind)
	}
	fields, err := attributes(tokens[2:], keys...)
	if err != nil {
		return Layer{}, err
	}
	rect, err := numbers(fields["rect"], "element rect", ",", 4)
	if err != nil {
		return Layer{}, err
	}
	layer.X, layer.Y, layer.Width, layer.Height = rect[0], rect[1], rect[2], rect[3]
	if err = readDimensions(fields["rect"], layer.Width, layer.Height); err != nil {
		return Layer{}, err
	}
	if layer.Opacity, err = num(fields["opacity"], "opacity", 0, 1, 1); err != nil {
		return Layer{}, err
	}
	switch layer.Kind {
	case "rect":
		layer.Color, err = readColor(fields["fill"], "")
		if err == nil {
			layer.Radius, err = num(fields["radius"], "radius", 0, min(layer.Width, layer.Height)/2, 0)
		}
	case "image":
		err = parseImage(&layer, fields)
	case "icon":
		name := fields["name"]
		if !identifier.MatchString(name.value) {
			return Layer{}, invalid(name, "invalid icon name")
		}
		layer.Icon = name.value
		layer.Color, err = readColor(fields["color"], "#FFFFFF")
	case "text":
		err = parseText(&layer, fields)
	}
	return layer, err
}

func parseImage(layer *Layer, fields map[string]token) error {
	var err error
	if layer.Asset, err = asset(fields["src"], fields["root"]); err != nil {
		return err
	}
	if tint := fields["tint"]; tint.column != 0 {
		if !literalColor.MatchString(tint.value) {
			return invalid(tint, "invalid image tint")
		}
		layer.Tint = strings.ToUpper(tint.value)
	}
	slice, scale := fields["slice"], fields["sliceScale"]
	if slice.column == 0 {
		if scale.column != 0 {
			return invalid(scale, "sliceScale requires slice")
		}
		layer.Fit, err = choose(fields["fit"], "fit", "contain", "cover", "stretch")
		return err
	}
	if fit := fields["fit"]; fit.column != 0 && fit.value != "stretch" {
		return invalid(fit, "sliced images require stretch fit")
	}
	borders, err := numbers(slice, "slice borders", ",", 4)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(borders, func(v float64) bool { return v < 0 || v > maxSize || v != math.Trunc(v) }) ||
		(borders[0]+borders[1]+borders[2]+borders[3] == 0) {
		return invalid(slice, "slice requires nonnegative integer borders with at least one positive border")
	}
	factor, err := num(scale, "slice scale", 0.000001, maxSize, 1)
	if err != nil {
		return err
	}
	layer.Fit = "stretch"
	layer.Slice = &NineSlice{Left: borders[0], Top: borders[1], Right: borders[2], Bottom: borders[3], Scale: factor}
	return nil
}

func parseText(layer *Layer, fields map[string]token) error {
	font, fontRoot, role := fields["font"], fields["fontRoot"], fields["fontRole"]
	var err error
	if font.column != 0 {
		if role.column != 0 {
			return invalid(role, "choose either font or fontRole")
		}
		layer.Asset, err = asset(font, fontRoot)
	} else {
		if fontRoot.column != 0 {
			return invalid(fontRoot, "fontRoot requires font")
		}
		layer.Font, err = choose(role, "font role", "body", "medium", "mono")
	}
	if err != nil {
		return err
	}
	if layer.Text, err = quoted(fields["value"], "text value", 4096); err != nil {
		return err
	}
	if layer.FontSize, err = num(fields["fontSize"], "fontSize", 1, 512, math.NaN()); err != nil {
		return err
	}
	if layer.Color, err = readColor(fields["color"], "#FFFFFF"); err != nil {
		return err
	}
	if weight := fields["fontWeight"]; weight.column != 0 {
		if layer.FontWeight, err = choose(weight, "font weight", "normal", "bold"); err != nil {
			return err
		}
	}
	layer.Align, err = choose(fields["alignment"], "alignment", "left", "center", "right")
	return err
}
