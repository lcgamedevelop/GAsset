package library

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
)

var ErrRecoveryHistoryChanged = errors.New("file recovery history changed; start from the first page")
var ErrOperationHistoryChanged = errors.New("file operation history changed; start from the first page")

const operationHistoryStream = "operations"

type fileHistoryOrder struct {
	Created int64     `json:"created"`
	Token   UndoToken `json:"token"`
}

type fileHistoryRow[Item any] struct {
	order fileHistoryOrder
	item  Item
}

type fileHistoryCursor struct {
	Scope         string           `json:"scope"`
	Revision      string           `json:"revision"`
	After         fileHistoryOrder `json:"after"`
	AvailableOnly bool             `json:"available_only,omitempty"`
	Stream        string           `json:"stream,omitempty"`
}

func compareFileHistoryOrder(left, right fileHistoryOrder) int {
	return cmp.Or(
		cmp.Compare(right.Created, left.Created),
		cmp.Compare(right.Token, left.Token),
	)
}

// Each walker supplies records that match the requested filter. Keep a bounded
// page while hashing the full result independently of directory listing order.
func pageFileHistory[Item any](ctx context.Context, session *Session, limit int, cursor string,
	availableOnly bool, stream string, validToken func(UndoToken) bool,
	walk func(func(fileHistoryOrder, Item) error) error) ([]Item, string, error) {
	if session == nil || session.Context.Err() != nil {
		return nil, "", ErrUndoUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if limit == 0 {
		limit = 40
	}
	if limit < 1 || limit > 100 {
		return nil, "", errors.New("file history limit must be between 1 and 100")
	}
	changedErr := ErrRecoveryHistoryChanged
	if stream == operationHistoryStream {
		changedErr = ErrOperationHistoryChanged
	}
	var query fileHistoryCursor
	if cursor != "" {
		query = decodeFileHistoryCursor(cursor, validToken)
		if query.Scope != session.Scope() || query.Revision == "" || query.AvailableOnly != availableOnly || query.Stream != stream {
			return nil, "", changedErr
		}
	}
	rows := make([]fileHistoryRow[Item], 0, limit+1)
	var revision [sha256.Size]byte
	err := walk(func(order fileHistoryOrder, item Item) error {
		body, err := json.Marshal(item)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(body)
		for i := range revision {
			revision[i] ^= hash[i]
		}
		if query.After.Token != "" && compareFileHistoryOrder(order, query.After) <= 0 {
			return nil
		}
		row := fileHistoryRow[Item]{order: order, item: item}
		index, _ := slices.BinarySearchFunc(rows, row, func(left, right fileHistoryRow[Item]) int {
			return compareFileHistoryOrder(left.order, right.order)
		})
		if index > limit {
			return nil
		}
		if len(rows) > limit {
			rows = rows[:limit]
		}
		rows = slices.Insert(rows, index, row)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	current := hex.EncodeToString(revision[:])
	if cursor != "" && query.Revision != current {
		return nil, "", changedErr
	}
	items := make([]Item, 0, min(limit, len(rows)))
	for _, row := range rows[:min(limit, len(rows))] {
		items = append(items, row.item)
	}
	var next string
	if len(rows) > limit {
		body, _ := json.Marshal(fileHistoryCursor{
			Scope: session.Scope(), Revision: current, After: rows[limit-1].order, AvailableOnly: availableOnly, Stream: stream,
		})
		next = base64.RawURLEncoding.EncodeToString(body)
	}
	return items, next, nil
}

func decodeFileHistoryCursor(cursor string, validToken func(UndoToken) bool) fileHistoryCursor {
	var query fileHistoryCursor
	if len(cursor) > 1024 {
		return query
	}
	body, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(body, &query) != nil || len(query.Revision) != 2*sha256.Size ||
		query.After.Created <= 0 || !validToken(query.After.Token) {
		return fileHistoryCursor{}
	}
	return query
}
