package documents

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

// DiagramReplacement is the normalized body and locator for a source span.
// Apply verifies the caller's selected span against the source before editing.
type DiagramReplacement struct {
	Body    string
	BlockID string
	initial string
	start   int
	end     int
}

func PrepareDiagramReplacement(blockID, body string) (DiagramReplacement, error) {
	if len(blockID) == 0 || len(blockID) > 64 || len(body) > DiagramSourceLimit ||
		!utf8.ValidString(body) || strings.ContainsRune(body, 0) || strings.HasPrefix(body, "\ufeff") {
		return DiagramReplacement{}, errors.New("invalid diagram locator or replacement text")
	}
	parts := strings.Split(blockID, ":")
	if len(parts) != 5 || (parts[0] != "document" && !strings.HasPrefix(parts[0], "mermaid-fence-")) {
		return DiagramReplacement{}, errors.New("invalid diagram body span")
	}
	start, startErr := strconv.Atoi(parts[1])
	end, endErr := strconv.Atoi(parts[2])
	if startErr != nil || endErr != nil || start < 0 || end < start || end > DiagramSourceLimit ||
		(parts[3] != "0" && parts[3] != "1") || (parts[4] != "0" && parts[4] != "1") {
		return DiagramReplacement{}, errors.New("invalid diagram body span")
	}
	standalone := parts[0] == "document"
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	hasNewline := strings.HasSuffix(body, "\n")
	if parts[4] == "1" && !hasNewline {
		body += "\n"
		hasNewline = true
	}
	if parts[3] == "1" {
		body = strings.ReplaceAll(body, "\n", "\r\n")
	}
	if len(body) > DiagramSourceLimit {
		return DiagramReplacement{}, errors.New("replacement diagram exceeds the source limit")
	}
	newline, crlf := parts[4], parts[3]
	if standalone {
		newline = strconv.Itoa(boolDigit(hasNewline))
		crlf = strconv.Itoa(boolDigit(strings.Contains(body, "\r\n")))
	}
	updated := fmt.Sprintf("%s:%d:%d:%s:%s", parts[0], start, start+len(body), crlf, newline)
	return DiagramReplacement{Body: body, BlockID: updated, initial: blockID, start: start, end: end}, nil
}

func (r DiagramReplacement) Apply(relative, kind string, source []byte) ([]byte, error) {
	if !utf8.Valid(source) {
		return nil, errors.New("diagram source must be valid UTF-8")
	}
	before := diagramSourceBlocks(relative, kind, string(source))
	match := func(block MarkdownDiagram) bool { return block.ID == r.initial }
	if r.end > len(source) || !slices.ContainsFunc(before, match) {
		return nil, library.ErrSourceRevision
	}
	size := len(source) - (r.end - r.start) + len(r.Body)
	if size > DiagramSourceLimit {
		return nil, errors.New("updated diagram exceeds the source limit")
	}
	candidate := make([]byte, 0, size)
	candidate = append(candidate, source[:r.start]...)
	candidate = append(candidate, r.Body...)
	candidate = append(candidate, source[r.end:]...)
	after := diagramSourceBlocks(relative, kind, string(candidate))
	if len(after) != len(before) || !slices.ContainsFunc(after, func(block MarkdownDiagram) bool {
		return block.ID == r.BlockID && block.Body == r.Body
	}) {
		return nil, errors.New("the replacement must remain a single diagram of the same kind within its original span")
	}
	return candidate, nil
}
