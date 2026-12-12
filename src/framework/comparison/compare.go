// Package comparison presents captured resource versions through the type registry.
package comparison

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/documents"
	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/lcgamedevelop/GAsset/src/framework/rendering"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const PreviewLimit = 16 << 20
const PreviewEdge = 1920
const textLimit = 72 << 10

// Snapshot gives the comparison service only captured bytes and an asset reader
// for the same version. Check verifies mutable sources after their last read.
type Snapshot struct {
	sdk.ComparisonSide
	Body      []byte
	ReadAsset func(context.Context, string, string, int) ([]byte, error)
	Check     func(context.Context) error
}

type Service struct {
	Renderer  *rendering.Renderer
	Compilers documents.Compilers
}

func (s Service) Compare(ctx context.Context, providers *plugins.Host, scope string, old, new Snapshot, dark bool) (
	sdk.ComparisonResult, [2][]byte, sdk.OwnerRef, error) {
	result := sdk.ComparisonResult{BeforeSide: old.ComparisonSide, AfterSide: new.ComparisonSide}
	pair := sdk.ComparisonRequest{Before: old.ComparisonSnapshot, After: new.ComparisonSnapshot}
	binding, err := providers.Comparison(ctx, scope, &pair, old.Body, new.Body)
	result.BeforeSide.ComparisonSnapshot, result.AfterSide.ComparisonSnapshot = pair.Before, pair.After
	result.Difference, result.Text, result.Diagnostic = textDifference(old, new)
	var previews [2][]byte
	if ctx.Err() != nil {
		return result, previews, sdk.OwnerRef{}, ctx.Err()
	}
	if err != nil {
		result.Diagnostic = diagnostic(err)
		return result, previews, sdk.OwnerRef{}, nil
	}
	if binding.Renderer == "" {
		return result, previews, sdk.OwnerRef{}, nil
	}
	result.Visual = true
	result.ProviderID, result.ProviderGeneration = binding.Owner.ProviderID, binding.Owner.Generation
	if binding.Renderer == "image" {
		result.Difference, result.Text = sdk.Difference{Binary: true}, false
	}
	var renders sync.WaitGroup
	for i, part := range []struct {
		input Snapshot
		side  *sdk.ComparisonSide
	}{{old, &result.BeforeSide}, {new, &result.AfterSide}} {
		if part.input.State != "present" {
			continue
		}
		renders.Go(func() {
			png, warning, err := s.preview(ctx, binding.Renderer, part.input, dark)
			if err != nil {
				part.side.Diagnostic = diagnostic(err)
				return
			}
			part.side.Diagnostic = warning
			previews[i], part.side.PreviewBytes = png, len(png)
		})
	}
	renders.Wait()
	if !OwnerCurrent(providers, binding.Owner) {
		result.Diagnostic = ErrProviderUnavailable
		result.Visual = false
		result.BeforeSide.PreviewBytes, result.AfterSide.PreviewBytes = 0, 0
		return result, [2][]byte{}, sdk.OwnerRef{}, nil
	}
	return result, previews, binding.Owner, ctx.Err()
}

const ErrProviderUnavailable = "the visual comparison provider is unavailable"

func OwnerCurrent(providers *plugins.Host, owner sdk.OwnerRef) bool {
	if owner.ProviderID == "" {
		return true
	}
	registered, active := providers.Find(owner.ProviderID)
	return active && registered.Generation == owner.Generation && providers.ScopeAvailable(owner.Scope)
}

func (s Service) preview(ctx context.Context, kind string, file Snapshot, dark bool) ([]byte, string, error) {
	if kind == "image" {
		if file.Check != nil {
			if err := file.Check(ctx); err != nil {
				return nil, "", err
			}
		}
		pixels, err := media.Thumbnail(file.Body, PreviewEdge)
		return boundedPreview(ctx, pixels, "", err)
	}
	source := rendering.Source{Kind: kind, Body: string(file.Body), CoverBackground: "transparent"}
	var warning string
	if compile := s.Compilers[kind]; compile != nil {
		prepared, err := compile(ctx, documents.CompileInput{
			Body: source.Body, CompileOptions: documents.CompileOptions{AllScreens: true, Dark: dark},
			ReadAsset: func(ctx context.Context, root, path string, limit int) ([]byte, error) {
				if file.ReadAsset == nil {
					return nil, errors.New("the captured version does not supply assets")
				}
				data, err := file.ReadAsset(ctx, root, path, limit)
				if err != nil && warning == "" {
					warning = diagnostic(fmt.Errorf("asset %q: %w", path, err))
				}
				return data, err
			},
		})
		if err != nil {
			return nil, "", err
		}
		source.Kind, source.Body = "svg", prepared.Body
	} else {
		switch kind {
		case "class", "mermaid", "mindmap":
			source.CoverBackground = "#FFFFFF"
		case "svg":
		default:
			return nil, "", errors.New("the provider selected an unsupported comparison renderer")
		}
	}
	if file.Check != nil {
		if err := file.Check(ctx); err != nil {
			return nil, "", err
		}
	}
	if s.Renderer == nil {
		return nil, "", errors.New("the document renderer is unavailable")
	}
	pixels, err := s.Renderer.Render(ctx, source, PreviewEdge)
	if err != nil && ctx.Err() == nil && (kind == "class" || kind == "mermaid" || kind == "mindmap") {
		if diagnostics, readErr := s.Renderer.ValidateMermaid(ctx, kind, source.Body); readErr == nil && len(diagnostics) > 0 {
			err = diagnostics[0]
		}
	}
	return boundedPreview(ctx, pixels, warning, err)
}

func boundedPreview(ctx context.Context, pixels []byte, warning string, err error) ([]byte, string, error) {
	if err != nil {
		return nil, "", err
	}
	if len(pixels) > PreviewLimit {
		return nil, "", errors.New("the rendered comparison exceeds its size limit")
	}
	return pixels, warning, ctx.Err()
}

func textDifference(before, after Snapshot) (sdk.Difference, bool, string) {
	for _, side := range []Snapshot{before, after} {
		if !utf8.Valid(side.Body) || bytes.IndexByte(side.Body, 0) >= 0 {
			return sdk.Difference{Binary: true}, false, ""
		}
		if len(side.Body) > textLimit {
			return sdk.Difference{}, false, "the file exceeds the text diff limit"
		}
	}
	result := sdk.Difference{Before: string(before.Body), After: string(after.Body)}
	encoded, _ := json.Marshal(result)
	if len(encoded) > 192<<10 {
		return sdk.Difference{}, false, "the file exceeds the text diff limit"
	}
	return result, before.State == "present" || after.State == "present", ""
}

func diagnostic(err error) string {
	text := strings.TrimSpace(err.Error())
	if len(text) <= 600 {
		return text
	}
	return strings.ToValidUTF8(text[:600], "") + "…"
}
