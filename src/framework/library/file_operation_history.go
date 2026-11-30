package library

import (
	"context"
	"errors"
	"io/fs"
	"time"
)

type OperationHistoryItem struct {
	ID                 UndoToken `json:"operation_id"`
	Action             Action    `json:"action"`
	UndoToken          UndoToken `json:"undo_token,omitempty"`
	Undone             bool      `json:"undone"`
	UndoPending        bool      `json:"undo_pending,omitempty"`
	PublicationPending bool      `json:"publication_pending,omitempty"`
	CleanupPending     bool      `json:"cleanup_pending,omitempty"`
	UndoOf             UndoToken `json:"undo_of,omitempty"`
	InverseID          UndoToken `json:"inverse_operation_id,omitempty"`
	RootID             string    `json:"root_id"`
	Path               string    `json:"path"`
	SourceRootID       string    `json:"source_root_id,omitempty"`
	SourcePath         string    `json:"source_path,omitempty"`
	CreatedAt          string    `json:"created_at"`
	UndoneAt           string    `json:"undone_at,omitempty"`
}

type OperationHistoryPage struct {
	Items  []OperationHistoryItem `json:"items"`
	Cursor string                 `json:"cursor,omitempty"`
}

// OperationHistory pages committed file actions, including deletion receipts.
func (f *Files) OperationHistory(ctx context.Context, session *Session, limit int, cursor string,
	availableOnly bool) (OperationHistoryPage, error) {
	f.write.Lock()
	defer f.write.Unlock()
	validToken := func(token UndoToken) bool { return validRecoveryToken(token) || validOperationToken(token) }
	items, next, err := pageFileHistory(ctx, session, limit, cursor, availableOnly, operationHistoryStream,
		validToken, func(visit func(fileHistoryOrder, OperationHistoryItem) error) error {
			return f.walkFileOperations(ctx, session, func(order fileHistoryOrder, item OperationHistoryItem) error {
				if availableOnly && item.UndoToken == "" {
					return nil
				}
				return visit(order, item)
			})
		})
	return OperationHistoryPage{Items: items, Cursor: next}, err
}

func (f *Files) walkFileOperations(ctx context.Context, session *Session,
	visit func(fileHistoryOrder, OperationHistoryItem) error) error {
	if err := f.walkRecoveryHistory(ctx, session, func(order fileHistoryOrder, row RecoveryHistoryItem) error {
		return visit(order, row.operationItem())
	}); err != nil {
		return err
	}
	return f.walkOperationHistory(ctx, session, func(row operationHistoryRow) error {
		return visit(fileHistoryOrder{Created: row.CreatedAt, Token: row.ID},
			row.operationItem())
	})
}

// OperationReceipt reads a single forward or inverse receipt from the current workspace.
func (f *Files) OperationReceipt(ctx context.Context, session *Session, id UndoToken,
	availableOnly bool) (OperationHistoryPage, error) {
	if !validRecoveryToken(id) && !validOperationToken(id) {
		return OperationHistoryPage{}, errors.New("invalid file operation ID")
	}
	f.write.Lock()
	defer f.write.Unlock()
	if err := ctx.Err(); err != nil {
		return OperationHistoryPage{}, err
	}
	item, err := f.operationReceipt(session, id)
	page := OperationHistoryPage{Items: []OperationHistoryItem{}}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUndoUnavailable) {
		return page, nil
	}
	if err != nil {
		return OperationHistoryPage{}, err
	}
	if !availableOnly || item.UndoToken != "" {
		page.Items = append(page.Items, item)
	}
	return page, nil
}

func (f *Files) operationReceipt(session *Session, id UndoToken) (OperationHistoryItem, error) {
	workspace, err := f.openRecovery(session, false)
	if err != nil {
		return OperationHistoryItem{}, err
	}
	defer workspace.Close()
	if validRecoveryToken(id) {
		_, row, err := readRecoveryHistoryRow(workspace, session, id)
		return row.operationItem(), err
	}
	record, err := readOperationRecord(workspace, session, id)
	if err != nil {
		return OperationHistoryItem{}, err
	}
	row, err := f.operationRow(workspace, session, record)
	return row.operationItem(), err
}

func (row RecoveryHistoryItem) operationItem() OperationHistoryItem {
	item := OperationHistoryItem{
		ID: row.Token, Action: Delete, RootID: row.RootID, Path: row.Path, CreatedAt: row.DeletedAt,
		Undone: row.State == RecoveryRestored, UndoneAt: row.RestoredAt, UndoOf: row.UndoOf,
		InverseID: row.InverseID, UndoPending: row.UndoPending,
	}
	if row.trashed {
		item.Action = Trash
	}
	if row.State == RecoveryAvailable || row.UndoPending {
		item.UndoToken = row.Token
	}
	return item
}

func (row operationHistoryRow) operationItem() OperationHistoryItem {
	item := OperationHistoryItem{
		ID: row.ID, Action: row.Action, RootID: row.OutputRootID, Path: row.OutputPath,
		SourceRootID: row.SourceRootID, SourcePath: row.SourcePath, Undone: row.UndoPublished,
		UndoPending: row.UndoPending, UndoOf: row.UndoOf, InverseID: row.InverseID,
		PublicationPending: row.PublicationPending, CleanupPending: row.CleanupPending,
		CreatedAt: time.Unix(0, row.CreatedAt).UTC().Format(time.RFC3339Nano),
	}
	if row.UndoneAt != 0 {
		item.UndoneAt = time.Unix(0, row.UndoneAt).UTC().Format(time.RFC3339Nano)
	}
	if row.UndoAvailable {
		item.UndoToken = row.ID
	}
	return item
}
