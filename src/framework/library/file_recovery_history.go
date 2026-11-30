package library

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type RecoveryHistoryState string

const (
	RecoveryAvailable RecoveryHistoryState = "available"
	RecoveryRestored  RecoveryHistoryState = "restored"
)

type RecoveryHistoryItem struct {
	Token       UndoToken            `json:"undo_token"`
	State       RecoveryHistoryState `json:"state"`
	RootID      string               `json:"root_id"`
	Path        string               `json:"path"`
	DeletedAt   string               `json:"deleted_at"`
	RestoredAt  string               `json:"restored_at,omitempty"`
	UndoOf      UndoToken            `json:"undo_of,omitempty"`
	InverseID   UndoToken            `json:"inverse_operation_id,omitempty"`
	UndoPending bool                 `json:"undo_pending,omitempty"`
	trashed     bool
}

type RecoveryHistoryPage struct {
	Items  []RecoveryHistoryItem `json:"items"`
	Cursor string                `json:"cursor,omitempty"`
}

func recoveryOrderOf(record recoveryRecord) fileHistoryOrder {
	return fileHistoryOrder{Created: max(record.Created, record.RetainedAt), Token: record.Token}
}

// RecoveryHistory pages retained and restored deletion receipts in the current workspace.
func (f *Files) RecoveryHistory(ctx context.Context, session *Session, limit int, cursor string,
	availableOnly bool) (RecoveryHistoryPage, error) {
	f.write.Lock()
	defer f.write.Unlock()
	items, next, err := pageFileHistory(ctx, session, limit, cursor, availableOnly, "", validRecoveryToken,
		func(visit func(fileHistoryOrder, RecoveryHistoryItem) error) error {
			return f.walkRecoveryHistory(ctx, session, func(order fileHistoryOrder, item RecoveryHistoryItem) error {
				if availableOnly && item.State != RecoveryAvailable && !item.UndoPending {
					return nil
				}
				return visit(order, item)
			})
		})
	return RecoveryHistoryPage{Items: items, Cursor: next}, err
}

func (f *Files) walkRecoveryHistory(ctx context.Context, session *Session,
	visit func(fileHistoryOrder, RecoveryHistoryItem) error) error {
	workspace, err := f.openRecovery(session, false)
	if errors.Is(err, ErrUndoUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	defer workspace.Close()
	return walkRecoverySlots(ctx, workspace, func(token UndoToken) error {
		order, item, err := readRecoveryHistoryRow(workspace, session, token)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUndoUnavailable) {
			return nil
		}
		if err != nil {
			return err
		}
		return visit(order, item)
	})
}

func walkRecoverySlots(ctx context.Context, workspace *os.Root, visit func(UndoToken) error) error {
	directory, err := workspace.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := directory.ReadDir(64)
		for _, entry := range entries {
			token := UndoToken(entry.Name())
			if entry.IsDir() && validRecoveryToken(token) {
				if err := visit(token); err != nil {
					return err
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func readRecoveryHistoryRow(workspace *os.Root, session *Session, token UndoToken) (fileHistoryOrder, RecoveryHistoryItem, error) {
	slot, _, err := openRecoveryDirectory(workspace, string(token))
	if err != nil {
		return fileHistoryOrder{}, RecoveryHistoryItem{}, err
	}
	defer slot.Close()
	_, assetErr := slot.Lstat(recoveryAsset)
	if assetErr != nil && !errors.Is(assetErr, fs.ErrNotExist) {
		return fileHistoryOrder{}, RecoveryHistoryItem{}, assetErr
	}
	record, err := readRecovery(slot, session, token)
	if err != nil {
		return fileHistoryOrder{}, RecoveryHistoryItem{}, err
	}
	if record.retentionPending() {
		return fileHistoryOrder{}, RecoveryHistoryItem{}, ErrUndoUnavailable
	}
	finished, err := record.readRestoreInverse(workspace, session)
	if err != nil {
		return fileHistoryOrder{}, RecoveryHistoryItem{}, err
	}
	state := RecoveryAvailable
	switch {
	case finished != 0 || record.RestoredAt != 0:
		state = RecoveryRestored
	case assetErr == nil:
		if err := record.checkRecoveryAvailability(); err != nil {
			return fileHistoryOrder{}, RecoveryHistoryItem{}, err
		}
	case record.RestoreStarted != 0 && record.matchesRestoredPath():
		state = RecoveryRestored
	default:
		return fileHistoryOrder{}, RecoveryHistoryItem{}, ErrUndoUnavailable
	}
	item := RecoveryHistoryItem{
		Token: token, State: state, RootID: record.Root.ID, Path: record.Relative,
		DeletedAt: time.Unix(0, max(record.Created, record.RetainedAt)).UTC().Format(time.RFC3339Nano),
		UndoOf:    record.OperationID,
		trashed:   record.Trashed,
	}
	if restored := max(record.RestoredAt, finished); restored != 0 {
		item.RestoredAt = time.Unix(0, restored).UTC().Format(time.RFC3339Nano)
	}
	if finished != 0 {
		item.InverseID = record.RestoreID
	}
	item.UndoPending = state == RecoveryRestored && finished == 0 && record.RestoreID != ""
	return recoveryOrderOf(record), item, nil
}

func (record recoveryRecord) matchesRestoredPath() bool {
	mount, err := openPhysicalMount(record.Root)
	if err != nil {
		return false
	}
	defer mount.Close()
	native := filepath.FromSlash(record.Relative)
	parent, identity, err := recoveryParent(mount, native)
	if err != nil {
		return false
	}
	defer parent.Close()
	if record.MountIdentity != identity.mount || record.ParentIdentity != identity.parent {
		return false
	}
	return record.hasRestoredIdentity(parent, filepath.Base(native))
}

func (record recoveryRecord) hasRestoredIdentity(parent *os.Root, name string) bool {
	expected := record.AssetIdentity
	if record.Cross != nil && record.Cross.RestoredIdentity != "" {
		expected = record.Cross.RestoredIdentity
	}
	actual, err := recoveryIdentity(parent, name, nil)
	return err == nil && actual == expected
}
