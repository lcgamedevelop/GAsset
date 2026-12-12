package diagramview

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMarkdownWorkspaceSourceTools(t *testing.T) {
	root := library.Root{ID: "drafts", Path: t.TempDir()}
	filename := filepath.Join(root.Path, "mixed.md")
	const firstClass = "classDiagram\r\n  class First\r\n"
	const secondClass = "classDiagram\r\n  class Later\r\n"
	const mindMap = "mindmap\r\n  root((Current))\r\n"
	text := "图形示例\r\n```mermaid\r\n" + firstClass + "```\r\n```mermaid\r\n" +
		mindMap + "```\r\n~~~Mermaid\r\n" + secondClass + "~~~\r\n"
	if err := os.WriteFile(filename, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	providers, err := plugins.OpenHost(t.Context(), t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer providers.CloseScope("")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session := indexedDiagramFixture(t, ctx, providers.Classify, root)
	rows, err := session.Catalog.List(ctx, library.Query{RootID: root.ID, Directory: "."})
	if err != nil || len(rows) != 1 {
		t.Fatalf("indexed Markdown fixture: %v, %v", rows, err)
	}
	entry := rows[0]
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	refresh := RegisterTools(server, session, providers, ToolOptions{})
	one, two := mcp.NewInMemoryTransports()
	connection, err := server.Connect(ctx, one, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture client", Version: "1"}, nil)
	commands, err := client.Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer commands.Close()
	assertTools := func(want ...string) {
		t.Helper()
		var discovered []string
		var cursor string
		for {
			page, err := commands.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
			if err != nil {
				t.Fatal(err)
			}
			for _, tool := range page.Tools {
				discovered = append(discovered, tool.Name)
			}
			cursor = page.NextCursor
			if cursor == "" {
				break
			}
		}
		slices.Sort(discovered)
		if !slices.Equal(discovered, want) {
			t.Fatalf("discovered %v, want %v", discovered, want)
		}
	}
	call := func(name string, input, output any, wantError bool) {
		t.Helper()
		reply, err := commands.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
		if err != nil || reply.IsError != wantError {
			t.Fatalf("%s: %+v, %v", name, reply, err)
		}
		if output != nil {
			data, err := json.Marshal(reply.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, output); err != nil {
				t.Fatal(err)
			}
		}
	}
	const class, mind = "gasset.diagram.class.", "gasset.diagram.mindmap."
	assertTools(class+"list", class+"list_blocks", class+"read", class+"read_block", mind+"list", mind+"list_blocks", mind+"read", mind+"read_block")
	var classes, mindmaps listResult
	input := listInput{ResourceID: strconv.FormatInt(entry.ID, 10)}
	call(class+"list_blocks", input, &classes, false)
	call(mind+"list_blocks", input, &mindmaps, false)
	if len(classes.Items) != 2 || len(mindmaps.Items) != 1 || classes.Items[1].Line != 11 ||
		mindmaps.Items[0].Line != 7 || mindmaps.Items[0].Title != "root" || classes.Items[1].RootID != root.ID {
		t.Fatalf("unexpected projections: class %#v; mind map %#v", classes, mindmaps)
	}
	loc := readInput{Locator: classes.Items[1].Locator}
	var chosen readResult
	call(class+"read_block", loc, &chosen, false)
	if chosen.Body != secondClass || chosen.Locator != loc.Locator || chosen.Path != "mixed.md" || chosen.Line != 11 {
		t.Fatalf("unexpected selected block: %#v", chosen)
	}
	call(mind+"read_block", loc, nil, true)
	var listed collectionResult
	call(class+"list", CollectionQuery{RootID: root.ID, Query: "MIXED", Limit: 1}, &listed, false)
	if len(listed.Items) != 1 || listed.Items[0] != classes.Items[0] || listed.Cursor == "" {
		t.Fatalf("unexpected first collection page: %#v", listed)
	}
	call(class+"list", CollectionQuery{RootID: root.ID, Query: "MIXED", Limit: 1, Cursor: listed.Cursor}, &listed, false)
	if len(listed.Items) != 1 || listed.Items[0] != classes.Items[1] || listed.Cursor != "" {
		t.Fatalf("unexpected second collection page: %#v", listed)
	}
	call(class+"read", loc, &chosen, false)
	if chosen.Locator != loc.Locator || chosen.Body != secondClass {
		t.Fatalf("unexpected read from collection result: %#v", chosen)
	}
	if err := os.WriteFile(filename, []byte(strings.Replace(text, "Later", "Other", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	call(class+"read_block", loc, nil, true)
	if err := providers.SetEnabled("class-diagrams", false); err != nil {
		t.Fatal(err)
	}
	call(class+"list_blocks", input, nil, true)
	refresh()
	assertTools(mind+"list", mind+"list_blocks", mind+"read", mind+"read_block")
	call(mind+"list_blocks", input, &mindmaps, false)
	providers.CloseScope(session.Scope())
	call(mind+"list_blocks", input, nil, true)
}
