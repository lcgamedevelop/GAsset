package documents

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const DiagramSourceLimit = 192 << 10

// DiagramLocator identifies a body span in an indexed file at an exact source revision.
type DiagramLocator struct {
	ResourceID   string `json:"resource_id" jsonschema:"indexed decimal asset ID in this workspace; reads also accept a verified imported UUID"`
	BlockID      string `json:"block_id" jsonschema:"diagram block ID returned by the provider"`
	FileRevision string `json:"file_revision" jsonschema:"exact source revision returned by the provider"`
}

type MarkdownDiagrams struct {
	Revision string
	Blocks   []MarkdownDiagram
}

type MarkdownDiagram struct {
	ID    string
	Title string
	Line  int
	Body  string
}

// ReadMarkdownDiagrams reads and projects one indexed Markdown source through the selected provider kind.
// An empty expected revision reads the current source. A locator read requires its exact revision.
func ReadMarkdownDiagrams(ctx context.Context, root library.Root, entry library.Entry, kind string, expectedRevision string) (MarkdownDiagrams, error) {
	if !strings.EqualFold(path.Ext(entry.Relative), ".md") {
		return MarkdownDiagrams{}, errors.New("expected an indexed Markdown file")
	}
	return ReadDiagramSource(ctx, root, entry, kind, expectedRevision)
}

// ReadDiagramSource reads matching blocks from one mounted standalone or fenced Mermaid source.
func ReadDiagramSource(ctx context.Context, root library.Root, entry library.Entry, kind string, expectedRevision string) (MarkdownDiagrams, error) {
	extension := strings.ToLower(path.Ext(entry.Relative))
	if root.ID == "" || root.ID != entry.RootID || entry.Directory || entry.Ignored || entry.Symlink ||
		(extension != ".md" && extension != ".mermaid" && extension != ".mmd") {
		return MarkdownDiagrams{}, errors.New("expected an indexed diagram source in the mounted root")
	}
	if kind != "class" && kind != "mindmap" {
		return MarkdownDiagrams{}, errors.New("unknown diagram kind")
	}
	limit := DiagramSourceLimit
	if extension != ".md" {
		// Existing Go standalone previews also support files larger than a Markdown analysis.
		limit = SourceLimit
	}
	snapshot, err := root.ReadSourceSnapshot(ctx, entry.Relative, limit)
	if err != nil {
		return MarkdownDiagrams{}, err
	}
	if expectedRevision != "" && expectedRevision != snapshot.Revision {
		return MarkdownDiagrams{}, library.ErrSourceRevision
	}
	return DiagramBlocksFromSnapshot(ctx, entry, kind, snapshot)
}

// DiagramBlocksFromSnapshot projects one source already read within its mounted scope and byte budget.
func DiagramBlocksFromSnapshot(ctx context.Context, entry library.Entry, kind string, snapshot library.SourceSnapshot) (MarkdownDiagrams, error) {
	if !utf8.Valid(snapshot.Body) {
		return MarkdownDiagrams{}, errors.New("diagram source must be valid UTF-8")
	}
	blocks := diagramSourceBlocks(entry.Relative, kind, string(snapshot.Body))
	return MarkdownDiagrams{Revision: snapshot.Revision, Blocks: blocks}, ctx.Err()
}

func diagramSourceBlocks(relative, kind, body string) []MarkdownDiagram {
	extension, filename := strings.ToLower(path.Ext(relative)), path.Base(relative)
	if extension == ".md" {
		return markdownBlocks(body, filename, kind)
	}
	if (extension != ".mmd" && extension != ".mermaid") || Header(strings.NewReader(body)) != kind {
		return nil
	}
	contents := strings.TrimPrefix(body, "\ufeff")
	id := StandaloneDiagramBlockID(body)
	return []MarkdownDiagram{{ID: id, Title: markdownDiagramTitle(contents, filename, kind), Line: 1, Body: contents}}
}

// StandaloneDiagramBlockID identifies the diagram span of the original standalone source.
func StandaloneDiagramBlockID(body string) string {
	start := len(body) - len(strings.TrimPrefix(body, "\ufeff"))
	return fmt.Sprintf("document:%d:%d:%d:%d", start, len(body), boolDigit(strings.Contains(body, "\r\n")),
		boolDigit(strings.HasSuffix(body, "\n")))
}

// RelocateMarkdownDiagram matches the original viewer's refresh rules after a source edit.
func RelocateMarkdownDiagram(previous MarkdownDiagrams, index int, latest MarkdownDiagrams) int {
	if index < 0 || index >= len(previous.Blocks) {
		return -1
	}
	if len(previous.Blocks) == 1 && len(latest.Blocks) == 1 {
		return 0
	}
	body := previous.Blocks[index].Body
	if match := uniqueMarkdownBody(latest.Blocks, body); match >= 0 && uniqueMarkdownBody(previous.Blocks, body) >= 0 {
		return match
	}
	if len(previous.Blocks) != len(latest.Blocks) {
		return -1
	}
	for i, block := range previous.Blocks {
		if i != index && block.Body != latest.Blocks[i].Body {
			return -1
		}
	}
	return index
}

func uniqueMarkdownBody(blocks []MarkdownDiagram, body string) int {
	match := -1
	for index, block := range blocks {
		if block.Body == body {
			if match >= 0 {
				return -1
			}
			match = index
		}
	}
	return match
}

func markdownBlocks(source, filename, kind string) []MarkdownDiagram {
	blocks := make([]MarkdownDiagram, 0)
	var fence byte
	var width, ordinal, bodyStart, bodyLine, offset int
	appendBlock := func(end int) {
		if bodyStart < 0 {
			return
		}
		body := source[bodyStart:end]
		if Header(strings.NewReader(body)) != kind {
			return
		}
		crlf := strings.Contains(body, "\r\n") ||
			!strings.Contains(body, "\n") && strings.Contains(source, "\r\n")
		id := fmt.Sprintf("mermaid-fence-%d:%d:%d:%d:1", ordinal, bodyStart, end, boolDigit(crlf))
		blocks = append(blocks, MarkdownDiagram{ID: id, Title: markdownDiagramTitle(body, filename, kind), Line: bodyLine, Body: body})
	}
	lineNumber := 0
	for raw := range strings.SplitAfterSeq(source, "\n") {
		lineNumber++
		line := strings.TrimRight(raw, "\r\n")
		if lineNumber == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		marker, length, info := markdownFence(line)
		if fence != 0 {
			if marker == fence && length >= width && info == "" {
				appendBlock(offset)
				fence = 0
			}
		} else if marker != 0 {
			fence, width, bodyStart = marker, length, -1
			language, _, _ := strings.Cut(info, " ")
			language, _, _ = strings.Cut(language, "\t")
			if strings.EqualFold(language, "mermaid") {
				ordinal++
				bodyStart, bodyLine = offset+len(raw), lineNumber+1
			}
		}
		offset += len(raw)
	}
	if fence != 0 {
		appendBlock(len(source))
	}
	return blocks
}

func markdownFence(line string) (marker byte, length int, info string) {
	content := strings.TrimLeft(line, " ")
	if len(line)-len(content) > 3 || len(content) < 3 || content[0] != '`' && content[0] != '~' {
		return 0, 0, ""
	}
	marker = content[0]
	for length < len(content) && content[length] == marker {
		length++
	}
	if length < 3 {
		return 0, 0, ""
	}
	return marker, length, strings.TrimSpace(content[length:])
}

func boolDigit(value bool) int {
	if value {
		return 1
	}
	return 0
}

func markdownDiagramTitle(body, filename, kind string) string {
	for line := range strings.SplitSeq(body, "\n") {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), "title:"); found {
			if title := strings.TrimSpace(value); title != "" {
				return title
			}
		}
	}
	if kind == "mindmap" {
		seenHeader := false
		for line := range strings.SplitSeq(body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "%%") {
				continue
			}
			if seenHeader {
				if position := strings.IndexAny(line, "([{"); position == 0 {
					line = strings.TrimSpace(strings.Trim(line, "()[]{}"))
				} else if position > 0 {
					line = line[:position]
				}
				if line != "" {
					return line
				}
				break
			}
			seenHeader = line == "mindmap" || strings.HasPrefix(line, "mindmap ")
		}
	}
	return filename
}
