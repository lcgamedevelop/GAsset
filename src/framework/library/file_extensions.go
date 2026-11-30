package library

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

const MaxExtensionFilters = 64
const MaxFilterExtensionBytes = 32
const ExtensionOptionBudget = 4 << 20

var ErrExtensionIndexChanged = errors.New("file extension index changed during discovery")

// FilterableExtension accepts the empty spelling for files without a suffix.
func FilterableExtension(extension string) bool {
	return extension == "" || len(extension) <= MaxFilterExtensionBytes &&
		strings.HasPrefix(extension, ".") && utf8.ValidString(extension) && !strings.ContainsAny(extension, "/\x00")
}

func (q *Query) SetExtensionFilters(extensions []string) error {
	if len(extensions) > MaxExtensionFilters {
		return fmt.Errorf("select up to %d file extensions", MaxExtensionFilters)
	}
	for _, extension := range extensions {
		if !FilterableExtension(extension) {
			return fmt.Errorf("file extensions must start with a dot and fit within %d bytes, or be empty", MaxFilterExtensionBytes)
		}
	}
	q.Extensions = extensions
	q.MatchExtensionCase = len(extensions) != 0
	return nil
}

func matchesExtension(name string, extensions []string, exact bool) bool {
	if !exact {
		name = strings.ToLower(name)
	}
	for _, extension := range extensions {
		if extension == "" {
			if !strings.Contains(name, ".") {
				return true
			}
			continue
		}
		if !exact {
			extension = strings.ToLower(extension)
		}
		if strings.HasSuffix(name, extension) {
			return true
		}
	}
	return false
}

type IndexedExtensions struct {
	Values   []string
	Revision int64
	Complete bool
	Limited  bool
}

// FileExtensions reads original spellings in the given index scope. Each
// batch releases SQLite before the next read, so scan publication can proceed.
func (c *Catalog) FileExtensions(ctx context.Context, scope Query, registered []string, search string, permitsPath func(string) bool) (IndexedExtensions, error) {
	revision, err := c.Revision(ctx)
	if err != nil {
		return IndexedExtensions{}, err
	}
	compound := make(map[string]bool)
	for _, extension := range registered {
		if strings.Count(extension, ".") > 1 {
			compound[strings.ToLower(extension)] = true
		}
	}
	result := IndexedExtensions{Revision: revision}
	seen := make(map[string]bool)
	remaining := ExtensionOptionBudget
	add := func(extension string) {
		if seen[extension] || !utf8.ValidString(extension) || !strings.Contains(extension, search) {
			return
		}
		cost := 64 + 6*len(extension)
		if cost > remaining {
			result.Limited = true
			return
		}
		remaining -= cost
		seen[extension] = true
		result.Values = append(result.Values, extension)
	}
	const batch = 1024
	filter, args := c.listFilter(scope)
	columns := `e.id, e.name`
	if permitsPath != nil {
		columns += `, e.path`
	}
	statement := `SELECT ` + columns + ` FROM entries e` + filter + ` AND e.directory = 0 AND e.id > ? ORDER BY e.id LIMIT ?`
	var after int64
	for !result.Limited {
		rows, err := c.db.Query(ctx, statement, append(args, after, batch)...)
		if err != nil {
			return IndexedExtensions{}, err
		}
		for _, row := range rows.Values {
			after = row[0].(int64)
			if permitsPath != nil && !permitsPath(row[2].(string)) {
				continue
			}
			name := row[1].(string)
			last := filepath.Ext(name)
			add(last)
			if len(compound) != 0 && last != "" {
				for index, char := range name[:len(name)-len(last)] {
					if char == '.' && compound[strings.ToLower(name[index:])] {
						add(name[index:])
					}
				}
			}
		}
		if len(rows.Values) < batch {
			break
		}
	}
	result.Complete, err = c.queryComplete(ctx, scope)
	if err != nil {
		return IndexedExtensions{}, err
	}
	current, err := c.Revision(ctx)
	if err != nil {
		return IndexedExtensions{}, err
	}
	if current != revision {
		return IndexedExtensions{}, ErrExtensionIndexChanged
	}
	slices.Sort(result.Values)
	return result, ctx.Err()
}
