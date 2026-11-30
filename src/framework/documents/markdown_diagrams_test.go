package documents

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestLegacyMarkdownDiagramSpans(t *testing.T) {
	// The production Merman analyzer returned these spans for this UTF-8 fixture.
	source := strings.Join([]string{
		"\ufeffIntro 中文", "```text", "```mermaid", "classDiagram", "Fake --> Hidden", "```", "",
		"```Mermaid", "classDiagram", "Upper --> Case", "```",
		"~~~mermaid", "mindmap", "  Root((主题))", "    Read", "~~~",
		"```mermaid extra", "---", "title: 写入类图", "---", "classDiagram", "  A --> B", "```",
		"  ```mermaid", "  mindmap", "    id[实际显示]", "      leaf", "  ```",
		"> ```mermaid", "> classDiagram", "> class Nested", "> ```",
		"```mermaid", "sequenceDiagram", "A->>B: HI", "```",
		"```mermaid", "classDiagram", "  A --> B", "",
	}, "\r\n")
	class := markdownBlocks(source, "legacy.md", "class")
	wantClass := []MarkdownDiagram{
		{"mermaid-fence-1:88:118:1:1", "legacy.md", 9, "classDiagram\r\nUpper --> Case\r\n"},
		{"mermaid-fence-3:195:251:1:1", "写入类图", 18, "---\r\ntitle: 写入类图\r\n---\r\nclassDiagram\r\n  A --> B\r\n"},
		{"mermaid-fence-6:432:457:1:1", "legacy.md", 38, "classDiagram\r\n  A --> B\r\n"},
	}
	if !slices.Equal(class, wantClass) {
		t.Fatalf("class projection: %#v", class)
	}
	mindmap := markdownBlocks(source, "legacy.md", "mindmap")
	wantMindmap := []MarkdownDiagram{
		{"mermaid-fence-2:135:172:1:1", "Root", 13, "mindmap\r\n  Root((主题))\r\n    Read\r\n"},
		{"mermaid-fence-4:270:315:1:1", "id", 25, "  mindmap\r\n    id[实际显示]\r\n      leaf\r\n"},
	}
	if !slices.Equal(mindmap, wantMindmap) {
		t.Fatalf("mind map projection: %#v", mindmap)
	}
	shaped := markdownBlocks("~~~mermaid\nmindmap\n  ((No explicit ID))\n    Child\n~~~\n", "legacy.md", "mindmap")
	if len(shaped) != 1 || shaped[0].Title != "No explicit ID" {
		t.Fatalf("anonymous shape title: %#v", shaped)
	}
}

func TestMarkdownDiagramRevisionAndMount(t *testing.T) {
	root := library.Root{ID: "source", Path: t.TempDir()}
	entry := library.Entry{RootID: root.ID, Relative: "diagram.MD"}
	filename := filepath.Join(root.Path, entry.Relative)
	contents := "```mermaid\n%%{init: {\n  'theme': 'base'\n}}%%\nclassDiagram-v2\nclass Alpha\n```"
	if err := os.WriteFile(filename, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := ReadMarkdownDiagrams(t.Context(), root, entry, "class", "")
	if err != nil || len(source.Revision) != 64 || len(source.Blocks) != 1 || !strings.Contains(source.Blocks[0].Body, "class Alpha") {
		t.Fatalf("read scoped source: %#v, %v", source, err)
	}
	info, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(strings.Replace(contents, "Alpha", "Bravo", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filename, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMarkdownDiagrams(t.Context(), root, entry, "class", source.Revision); !errors.Is(err, library.ErrSourceRevision) {
		t.Fatalf("expected same-size changed bytes to invalidate the locator, got %v", err)
	}
	wrongRoot := root
	wrongRoot.ID = "another"
	if _, err := ReadMarkdownDiagrams(t.Context(), wrongRoot, entry, "class", ""); err == nil {
		t.Fatal("a different root admitted the source")
	}
	if err := os.WriteFile(filename, []byte(strings.Repeat("x", DiagramSourceLimit+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMarkdownDiagrams(t.Context(), root, entry, "class", ""); err == nil {
		t.Fatal("read admitted a Markdown source beyond its budget")
	}
}

func TestRelocateMarkdownDiagram(t *testing.T) {
	document := func(bodies ...string) MarkdownDiagrams {
		var source MarkdownDiagrams
		for _, body := range bodies {
			source.Blocks = append(source.Blocks, MarkdownDiagram{Body: body})
		}
		return source
	}
	for _, test := range []struct {
		name         string
		before, next MarkdownDiagrams
		index, want  int
	}{
		{"relocated unchanged", document("one", "selected"), document("selected", "new", "one"), 1, 0},
		{"edited sole entry", document("selected"), document("changed"), 0, 0},
		{"edited in place", document("one", "selected", "three"), document("one", "changed", "three"), 1, 1},
		{"duplicates ambiguous", document("same", "same"), document("new", "same", "same"), 0, -1},
		{"several edits ambiguous", document("one", "selected"), document("also changed", "changed"), 1, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if position := RelocateMarkdownDiagram(test.before, test.index, test.next); position != test.want {
				t.Fatalf("target position = %d, want %d", position, test.want)
			}
		})
	}
}
