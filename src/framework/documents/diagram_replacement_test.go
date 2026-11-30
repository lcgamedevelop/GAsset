package documents

import (
	"errors"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestDiagramReplacementKeepsSourceBytes(t *testing.T) {
	body := "classDiagram\r\nclass First\r\n"
	before := "\ufeff图形说明\r\n~~~mermaid\r\n" + body +
		"~~~\r\n\r\n```mermaid\r\nmindmap\r\n  Other\r\n```\r\n"
	block := diagramSourceBlocks("mixed.md", "class", before)[0]
	change, err := PrepareDiagramReplacement(block.ID, "classDiagram\nclass Replacement")
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := change.Apply("mixed.md", "class", []byte(before))
	want := strings.Replace(before, body, "classDiagram\r\nclass Replacement\r\n", 1)
	if err != nil || string(candidate) != want {
		t.Fatalf("unexpected edited Markdown: %q %v", candidate, err)
	}
	block = diagramSourceBlocks("mixed.md", "class", string(candidate))[0]
	if block.ID != change.BlockID || block.Body != change.Body {
		t.Fatalf("new locator cannot read the replacement: %+v", block)
	}
	if _, err := change.Apply("mixed.md", "mindmap", []byte(before)); !errors.Is(err, library.ErrSourceRevision) {
		t.Fatalf("wrong provider admitted the source span: %v", err)
	}
	escape, err := PrepareDiagramReplacement(block.ID, "classDiagram\nclass Escaped\n~~~\n~~~mermaid\nclassDiagram\nclass Injected")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := escape.Apply("mixed.md", "class", candidate); err == nil {
		t.Fatal("replacement admitted a changed Mermaid fence")
	}
}

func TestDiagramReplacementStandaloneLocator(t *testing.T) {
	const source = "\ufeffclassDiagram\r\nclass Old"
	block := diagramSourceBlocks("old.MMD", "class", source)[0]
	change, err := PrepareDiagramReplacement(block.ID, "classDiagram\nclass New\n")
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := change.Apply("old.MMD", "class", []byte(source))
	if err != nil || string(candidate) != "\ufeffclassDiagram\r\nclass New\r\n" {
		t.Fatalf("unexpected standalone bytes: %q %v", candidate, err)
	}
	observed := diagramSourceBlocks("old.MMD", "class", string(candidate))[0]
	if observed.ID != change.BlockID || observed.Body != change.Body {
		t.Fatalf("new standalone locator cannot read its new trailing newline: %+v", observed)
	}
}
