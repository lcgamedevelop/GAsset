package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	recoveryStore     = "recovery-objects"
	recoveryPrefix    = "delete-"
	recoveryAsset     = "asset"
	recoveryManifest  = "receipt.json"
	recoveryVersion   = 1
	maxRecoveryRecord = 16 << 10
)

type recoveryRecord struct {
	Version         int                  `json:"version"`
	Token           UndoToken            `json:"token"`
	WorkspaceID     string               `json:"workspace_id"`
	Trashed         bool                 `json:"trashed,omitempty"`
	Created         int64                `json:"created"`
	RestoreStarted  int64                `json:"restore_started,omitempty"`
	RestoredAt      int64                `json:"restored_at,omitempty"`
	RestoreID       UndoToken            `json:"restore_id,omitempty"`
	RestoreProof    *operationProof      `json:"restore_proof,omitempty"`
	OperationID     UndoToken            `json:"operation_id,omitempty"`
	OperationDigest string               `json:"operation_digest,omitempty"`
	RetainedAt      int64                `json:"retained_at,omitempty"`
	Root            Root                 `json:"root"`
	Relative        string               `json:"relative"`
	MountIdentity   string               `json:"mount_identity"`
	ParentIdentity  string               `json:"parent_identity"`
	AssetIdentity   string               `json:"asset_identity"`
	Digest          string               `json:"digest"`
	Cross           *recoveryCrossVolume `json:"cross_volume,omitempty"`
}

func validRecoveryToken(token UndoToken) bool {
	value, ok := strings.CutPrefix(string(token), recoveryPrefix)
	return ok && len(value) >= 26 && len(value) <= 64 &&
		strings.IndexFunc(value, func(r rune) bool {
			return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
		}) < 0
}

// LastRecovery finds the latest delete whose journal and mounted scope are
// available. Restoration itself verifies the object's physical identity and bytes.
func (f *Files) LastRecovery(ctx context.Context, session *Session) (UndoToken, error) {
	f.write.Lock()
	defer f.write.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	workspace, err := f.openRecovery(session, false)
	if err != nil {
		return "", err
	}
	defer workspace.Close()
	var latest recoveryRecord
	if err := walkRecoverySlots(ctx, workspace, func(token UndoToken) error {
		record, err := findRecovery(workspace, session, token)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUndoUnavailable) {
			return nil
		}
		if err != nil {
			return err
		}
		if compareFileHistoryOrder(recoveryOrderOf(record), recoveryOrderOf(latest)) < 0 {
			latest = record
		}
		return nil
	}); err != nil {
		return "", err
	}
	if latest.Token == "" {
		return "", ErrUndoUnavailable
	}
	return latest.Token, nil
}

func (f *Files) deleteRecoverable(ctx context.Context, mount *os.Root, request FileRequest) (Receipt, error) {
	if request.Session == nil || f.recoveryStateDir == "" {
		return Receipt{}, ErrUndoUnavailable
	}
	relative := request.Source.Relative
	if relative == "" || !ValidTransferPath(relative) {
		return Receipt{}, errors.New("invalid file recovery source")
	}
	native := filepath.FromSlash(relative)
	name := filepath.Base(native)
	oldPath := filepath.Join(request.SourceRoot.Path, native)
	if err := f.checkRecoveryStorage(oldPath, request.Source.Directory); err != nil {
		return Receipt{}, err
	}
	parent, identity, err := recoveryParent(mount, native)
	if err != nil {
		return Receipt{}, errors.Join(ErrSourceRevision, err)
	}
	defer parent.Close()
	if err := verifyRecoverySelection(request, parent, name); err != nil {
		return Receipt{}, err
	}
	items, err := captureUndoItems(ctx, parent, name)
	if err != nil {
		return Receipt{}, err
	}
	if request.expectedSelectionProof != "" && selectionTransferProof(items) != request.expectedSelectionProof {
		return Receipt{}, ErrSourceRevision
	}
	assetIdentity, err := recoveryIdentity(parent, name, items[0].info)
	if err != nil {
		return Receipt{}, err
	}
	token := UndoToken(recoveryPrefix + rand.Text())
	record := recoveryRecord{
		Version: recoveryVersion, Token: token, WorkspaceID: request.Session.Workspace.ID, Created: time.Now().UnixNano(),
		Trashed: request.Action == Trash,
		Root:    Root{ID: request.SourceRoot.ID, Path: request.SourceRoot.Path}, Relative: relative, MountIdentity: identity.mount,
		ParentIdentity: identity.parent, AssetIdentity: assetIdentity, Digest: recoveryDigest(items),
	}
	workspace, err := f.openRecovery(request.Session, true)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	if err := workspace.Mkdir(string(token), 0o700); err != nil {
		return Receipt{}, err
	}
	slot, slotInfo, err := openRecoveryDirectory(workspace, string(token))
	if err != nil {
		return Receipt{}, err
	}
	defer slot.Close()
	keepSlot := false
	defer func() {
		if !keepSlot {
			discardRecovery(workspace, slot, string(token), slotInfo)
		}
	}()
	if err := writeRecoveryRecord(ctx, slot, record, false); err != nil {
		return Receipt{}, err
	}
	if err := syncRecoveryDirectory(workspace); err != nil {
		return Receipt{}, err
	}
	if err := record.verifyParent(native, parent); err != nil {
		return Receipt{}, errors.Join(ErrSourceRevision, err)
	}
	if err := verifySource(mount, request.Source); err != nil {
		return Receipt{}, errors.Join(ErrSourceRevision, err)
	}
	if err := checkedIdentity(parent, name, items[0].info, true); err != nil {
		return Receipt{}, errors.Join(ErrSourceRevision, err)
	}
	if err := errors.Join(ctx.Err(), request.Session.Context.Err()); err != nil {
		return Receipt{}, err
	}
	if request.beforeRetirement != nil {
		if err := request.beforeRetirement(); err != nil {
			return Receipt{}, err
		}
	}
	receipt := Receipt{Action: request.Action, Path: oldPath, UndoToken: token}
	if err := moveUnoccupied(parent, name, slot, recoveryAsset); err != nil {
		if errors.Is(err, errCrossVolume) {
			result, err := record.deleteAcrossVolumes(ctx, request.Session, parent, slot, name, items, receipt)
			keepSlot = result.Path != ""
			return result, err
		}
		return Receipt{}, err
	}
	keepSlot = true
	movedIdentity, identityErr := recoveryIdentity(slot, recoveryAsset, nil)
	if err := record.verifyAsset(context.WithoutCancel(ctx), slot, recoveryAsset); err != nil {
		// Keep unmatched objects and the write-ahead record if the original
		// path is now occupied. No cleanup may discard the moved object.
		current, identifyErr := recoveryIdentity(slot, recoveryAsset, nil)
		if identityErr != nil || identifyErr != nil || current != movedIdentity {
			return receipt, errors.Join(err, identityErr, identifyErr)
		}
		if backErr := moveUnoccupied(slot, recoveryAsset, parent, name); backErr != nil {
			return receipt, errors.Join(err, backErr)
		}
		syncErr := errors.Join(syncRecoveryDirectory(parent), syncRecoveryDirectory(slot))
		keepSlot = syncErr != nil
		return Receipt{}, errors.Join(ErrSourceRevision, err, syncErr)
	}
	return receipt, errors.Join(syncRecoveryDirectory(slot), syncRecoveryDirectory(parent))
}

func (f *Files) restoreRecovery(ctx context.Context, session *Session, token UndoToken) (Receipt, error) {
	workspace, err := f.openRecovery(session, false)
	if err != nil {
		return Receipt{}, err
	}
	defer workspace.Close()
	slot, _, err := openRecoveryDirectory(workspace, string(token))
	if errors.Is(err, fs.ErrNotExist) {
		return Receipt{}, ErrUndoUnavailable
	}
	if err != nil {
		return Receipt{}, err
	}
	defer slot.Close()
	record, err := readRecovery(slot, session, token)
	if err != nil {
		return Receipt{}, err
	}
	if record.retentionPending() {
		return Receipt{}, ErrUndoUnavailable
	}
	if finished, err := record.readRestoreInverse(workspace, session); err != nil {
		return Receipt{}, err
	} else if finished != 0 {
		return record.restoreReceipt(), record.commitRestore(ctx, workspace, slot, finished)
	}
	if record.RestoredAt != 0 {
		return Receipt{}, ErrUndoUnavailable
	}
	mount, err := openPhysicalMount(record.Root)
	if err != nil {
		return Receipt{}, errors.Join(ErrUndoChanged, err)
	}
	defer mount.Close()
	native := filepath.FromSlash(record.Relative)
	parent, identity, err := recoveryParent(mount, native)
	if err != nil {
		return Receipt{}, errors.Join(ErrUndoChanged, err)
	}
	defer parent.Close()
	if record.MountIdentity != identity.mount || record.ParentIdentity != identity.parent {
		return Receipt{}, ErrUndoChanged
	}
	if record.Cross != nil {
		if err := record.checkCrossVolumeRetirement(parent); err != nil {
			return Receipt{}, err
		}
	}
	name := filepath.Base(native)
	receipt := record.restoreReceipt()
	if _, err := slot.Lstat(recoveryAsset); errors.Is(err, fs.ErrNotExist) {
		if record.RestoreStarted == 0 || !record.hasRestoredIdentity(parent, name) {
			return Receipt{}, ErrUndoUnavailable
		}
		if record.RestoreID != "" {
			if record.RestoreProof == nil {
				return Receipt{}, ErrUndoChanged
			}
			if err := record.RestoreProof.verify(ctx, parent, name); err != nil {
				return Receipt{}, err
			}
		}
		// Publication outlived its final journal write. Finish the
		// receipt without moving or replacing the already-restored item.
		if err := errors.Join(syncRecoveryDirectory(parent), syncRecoveryDirectory(slot)); err != nil {
			return receipt, err
		}
		return receipt, recordRestoreResult(ctx, workspace, slot, parent, session, token, receipt, nil, nil)
	} else if err != nil {
		return Receipt{}, err
	}
	items, err := record.verifiedAssetItems(ctx, slot, recoveryAsset)
	if err != nil {
		return Receipt{}, err
	}
	if err := errors.Join(ctx.Err(), session.Context.Err()); err != nil {
		return Receipt{}, err
	}
	if err := record.prepareRestore(ctx, slot, items); err != nil {
		return Receipt{}, err
	}
	receipt = record.restoreReceipt()
	if err := errors.Join(ctx.Err(), session.Context.Err(), record.verifyParent(native, parent)); err != nil {
		return Receipt{}, err
	}
	if record.Cross != nil {
		result, err := record.restoreAcrossVolumes(ctx, session, parent, slot, name, receipt)
		return result, recordRestoreResult(ctx, workspace, slot, parent, session, token, result, err, nil)
	}
	if err := moveUnoccupied(slot, recoveryAsset, parent, name); err != nil {
		if errors.Is(err, errCrossVolume) {
			result, err := record.restoreAcrossVolumes(ctx, session, parent, slot, name, receipt)
			return result, recordRestoreResult(ctx, workspace, slot, parent, session, token, result, err, nil)
		}
		return Receipt{}, err
	}
	if err := errors.Join(syncRecoveryDirectory(parent), syncRecoveryDirectory(slot)); err != nil {
		return receipt, err
	}
	return receipt, recordRestoreResult(ctx, workspace, slot, parent, session, token, receipt, nil, items)
}

func (f *Files) openRecovery(session *Session, create bool) (*os.Root, error) {
	if f.recoveryStateDir == "" || session == nil || session.Context.Err() != nil ||
		!ValidName(session.Workspace.ID) {
		return nil, ErrUndoUnavailable
	}
	state, err := os.OpenRoot(f.recoveryStateDir)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	openChild := func(parent *os.Root, name string) (*os.Root, error) {
		if create {
			if err := parent.Mkdir(name, 0o700); err == nil {
				if err := syncRecoveryDirectory(parent); err != nil {
					return nil, err
				}
			} else if !errors.Is(err, fs.ErrExist) {
				return nil, err
			}
		}
		child, _, err := openRecoveryDirectory(parent, name)
		if errors.Is(err, fs.ErrNotExist) && !create {
			return nil, ErrUndoUnavailable
		}
		return child, err
	}
	store, err := openChild(state, recoveryStore)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return openChild(store, session.Workspace.ID)
}

func openRecoveryDirectory(parent *os.Root, name string) (*os.Root, fs.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, ErrUndoChanged
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, nil, err
	}
	if err := checkedIdentity(root, ".", info, false); err != nil {
		_ = root.Close()
		return nil, nil, errors.Join(ErrUndoChanged, err)
	}
	return root, info, nil
}

func findRecovery(workspace *os.Root, session *Session, token UndoToken) (recoveryRecord, error) {
	slot, _, err := openRecoveryDirectory(workspace, string(token))
	if err != nil {
		return recoveryRecord{}, err
	}
	defer slot.Close()
	if _, err := slot.Lstat(recoveryAsset); err != nil {
		return recoveryRecord{}, err
	}
	record, err := readRecovery(slot, session, token)
	if err == nil && record.RestoredAt != 0 {
		return recoveryRecord{}, ErrUndoUnavailable
	}
	if err != nil {
		return recoveryRecord{}, err
	}
	return record, record.checkRecoveryAvailability()
}

func (record recoveryRecord) checkRecoveryAvailability() error {
	if record.retentionPending() {
		return ErrUndoUnavailable
	}
	if record.Cross == nil || record.Cross.SourceStageIdentity == "" || record.Cross.SourceRetired {
		return nil
	}
	mount, err := openPhysicalMount(record.Root)
	if err != nil {
		return errors.Join(ErrUndoUnavailable, err)
	}
	defer mount.Close()
	parent, identity, err := recoveryParent(mount, filepath.FromSlash(record.Relative))
	if err != nil {
		return errors.Join(ErrUndoUnavailable, err)
	}
	defer parent.Close()
	if record.MountIdentity != identity.mount || record.ParentIdentity != identity.parent {
		return ErrUndoUnavailable
	}
	return record.checkCrossVolumeRetirement(parent)
}

func writeRecoveryRecord(ctx context.Context, slot *os.Root, record recoveryRecord, replace bool) error {
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(body) > maxRecoveryRecord {
		return errors.New("the file recovery record exceeds its storage budget")
	}
	if err := writeRootFileContext(ctx, slot, recoveryManifest, func(file *os.File) error {
		_, err := file.Write(body)
		return err
	}, replace); err != nil {
		return err
	}
	return syncRecoveryDirectory(slot)
}

func readRecovery(slot *os.Root, session *Session, token UndoToken) (recoveryRecord, error) {
	info, err := slot.Lstat(recoveryManifest)
	if errors.Is(err, fs.ErrNotExist) {
		return recoveryRecord{}, ErrUndoUnavailable
	}
	if err != nil {
		return recoveryRecord{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRecoveryRecord {
		return recoveryRecord{}, ErrUndoChanged
	}
	file, err := slot.Open(recoveryManifest)
	if err != nil {
		return recoveryRecord{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameSource(info, opened) {
		return recoveryRecord{}, ErrUndoChanged
	}
	var record recoveryRecord
	decoder := json.NewDecoder(io.LimitReader(file, maxRecoveryRecord+1))
	if err := decoder.Decode(&record); err != nil {
		return recoveryRecord{}, errors.Join(ErrUndoChanged, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return recoveryRecord{}, ErrUndoChanged
	}
	if record.Version != recoveryVersion || record.Token != token || record.Created <= 0 ||
		record.RestoreStarted < 0 || record.RestoredAt < 0 ||
		record.RestoreStarted != 0 && record.RestoreStarted < record.Created ||
		record.RestoredAt != 0 && (record.RestoreStarted == 0 || record.RestoredAt < record.RestoreStarted) ||
		!filepath.IsAbs(record.Root.Path) || record.Relative == "" || !ValidTransferPath(record.Relative) ||
		record.MountIdentity == "" || record.ParentIdentity == "" || record.AssetIdentity == "" ||
		len(record.Digest) != sha256.Size*2 {
		return recoveryRecord{}, ErrUndoChanged
	}
	if record.WorkspaceID != session.Workspace.ID || !undoRootAllowed(session, record.Root) {
		return recoveryRecord{}, ErrUndoUnavailable
	}
	if record.Cross != nil && !record.Cross.valid() || !record.validRetention() || !record.validRestore() {
		return recoveryRecord{}, ErrUndoChanged
	}
	return record, nil
}

func (f *Files) checkRecoveryStorage(source string, directory bool) error {
	physicalState, err := filepath.EvalSymlinks(f.recoveryStateDir)
	if err != nil || !directory {
		return err
	}
	physicalSource, err := filepath.EvalSymlinks(source)
	if err != nil {
		return errors.Join(ErrSourceRevision, err)
	}
	if contained, err := filepath.Rel(physicalSource, physicalState); err == nil && filepath.IsLocal(contained) {
		return errors.New("the selected folder contains application recovery storage")
	}
	return nil
}

func discardRecovery(workspace, slot *os.Root, token string, info fs.FileInfo) {
	if checkedIdentity(workspace, token, info, false) != nil {
		return
	}
	// A pre-publication failure can leave a journal without an asset.
	// Preserve the slot while it still holds a recovery object.
	if _, err := slot.Lstat(recoveryAsset); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	_ = slot.Remove(recoveryManifest)
	_ = workspace.Remove(token)
	_ = syncRecoveryDirectory(workspace)
}

type recoveryLocationIdentity struct {
	mount  string
	parent string
}

func recoveryParent(mount *os.Root, relative string) (*os.Root, recoveryLocationIdentity, error) {
	directory := filepath.Dir(relative)
	if err := verifyScanDirectory(mount, filepath.ToSlash(directory)); err != nil {
		return nil, recoveryLocationIdentity{}, err
	}
	mountID, err := recoveryIdentity(mount, ".", nil)
	if err != nil {
		return nil, recoveryLocationIdentity{}, err
	}
	parent, info, err := openRecoveryDirectory(mount, directory)
	if err != nil {
		return nil, recoveryLocationIdentity{}, err
	}
	parentID, err := recoveryIdentity(parent, ".", info)
	if err != nil {
		_ = parent.Close()
		return nil, recoveryLocationIdentity{}, err
	}
	return parent, recoveryLocationIdentity{mount: mountID, parent: parentID}, nil
}

func (record recoveryRecord) verifyParent(relative string, previous *os.Root) error {
	mount, err := openPhysicalMount(record.Root)
	if err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	defer mount.Close()
	current, identity, err := recoveryParent(mount, relative)
	if err != nil {
		return errors.Join(ErrUndoChanged, err)
	}
	defer current.Close()
	info, err := previous.Stat(".")
	if err != nil || checkedIdentity(current, ".", info, false) != nil ||
		record.MountIdentity != identity.mount || record.ParentIdentity != identity.parent {
		return ErrUndoChanged
	}
	return nil
}

func verifyRecoverySelection(request FileRequest, parent *os.Root, name string) error {
	selection := request.SourceSelection
	if selection.info == nil {
		return nil
	}
	relative := filepath.FromSlash(request.Source.Relative)
	if selection.session != request.Session ||
		selection.parent.Path != filepath.Join(request.SourceRoot.Path, filepath.Dir(relative)) ||
		selection.Name() != name || checkedIdentity(parent, ".", selection.parent.info, false) != nil ||
		checkedIdentity(parent, name, selection.info, true) != nil {
		return ErrSourceRevision
	}
	return nil
}

func recoveryIdentity(root *os.Root, name string, before fs.FileInfo) (string, error) {
	if before == nil {
		var err error
		before, err = root.Lstat(name)
		if err != nil {
			return "", err
		}
	}
	if !before.IsDir() && !before.Mode().IsRegular() {
		return "", ErrUndoChanged
	}
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) {
		return "", ErrUndoChanged
	}
	return FileIdentity(file)
}

func recoveryDigest(items []undoItem) string {
	hash := sha256.New()
	for _, item := range items {
		size := int64(0)
		if !item.info.IsDir() {
			size = item.info.Size()
		}
		_, _ = fmt.Fprintf(hash, "%d:%s:%d:%d:%d:%x\n", len(item.relative), item.relative,
			item.info.Mode(), item.info.ModTime().UnixNano(), size, item.digest)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func (record recoveryRecord) verifyAsset(ctx context.Context, root *os.Root, name string) error {
	_, err := record.verifiedAssetItems(ctx, root, name)
	return err
}

func (record recoveryRecord) verifiedAssetItems(ctx context.Context, root *os.Root, name string) ([]undoItem, error) {
	items, err := captureUndoItems(ctx, root, name)
	if err != nil {
		return nil, errors.Join(ErrUndoChanged, err)
	}
	identity, err := recoveryIdentity(root, name, items[0].info)
	if err != nil || identity != record.AssetIdentity || recoveryDigest(items) != record.Digest {
		return nil, errors.Join(ErrUndoChanged, err)
	}
	return items, nil
}
