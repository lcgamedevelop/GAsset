package automation

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

func TestCompletedUploadsReleaseQuotaAndReplay(t *testing.T) {
	ctx := t.Context()
	state, mount := t.TempDir(), t.TempDir()
	session, err := library.OpenSession(ctx, state, library.Workspace{
		ID: "fixture", Roots: []library.Root{{ID: "root", Path: mount}},
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	broker := newTransferBroker(session, library.NewFiles(state), state)
	defer broker.close()

	body := []byte("upload fixture")
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	encoded := base64.StdEncoding.EncodeToString(body)
	var firstID string
	var first uploadReceipt
	for index := range transferMaxActive + 2 {
		name := fmt.Sprintf("asset-%02d.txt", index)
		lease, err := broker.upload(ctx, beginUploadRequest{
			Root: "root", Name: name, Bytes: int64(len(body)), SHA256: digest, KeepBoth: true,
		}, false)
		if err != nil {
			t.Fatalf("begin upload %d: %v", index, err)
		}
		_, err = broker.write(ctx, writeTransferRequest{transferID: transferID{ID: lease.ID}, Data: encoded})
		if err != nil {
			t.Fatalf("write upload %d: %v", index, err)
		}
		receipt, err := broker.commit(ctx, lease.ID)
		if err != nil || receipt.Path != name || receipt.OperationID == "" || receipt.OperationID != receipt.UndoToken {
			t.Fatalf("commit upload %d: %+v, %v", index, receipt, err)
		}
		if index == 0 {
			firstID, first = lease.ID, receipt
		}
	}
	replay, err := broker.commit(ctx, firstID)
	if err != nil || replay != first {
		t.Fatalf("commit replay: %+v, %v; original %+v", replay, err, first)
	}
	actual, err := os.ReadFile(filepath.Join(mount, first.Name))
	if err != nil || string(actual) != string(body) {
		t.Fatalf("uploaded asset: %q, %v", actual, err)
	}
	entries, err := os.ReadDir(mount)
	if err != nil || len(entries) != transferMaxActive+2 {
		t.Fatalf("destination has %d entries after replay, %v", len(entries), err)
	}
	entries, err = os.ReadDir(broker.stageDirectory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging directory has %d entries after completion, %v", len(entries), err)
	}
}

func TestTransferAdmissionBoundsCompletedReceipts(t *testing.T) {
	broker := newTransferBroker(nil, nil, t.TempDir())
	defer broker.close()
	var oldestID, latestID string
	for index := range transferMaxLeases + 1 {
		lease := &transferLease{charge: transferMaxBytes, receipt: &uploadReceipt{Name: "saved.txt"}}
		id, err := broker.save(lease)
		if err != nil {
			t.Fatalf("admit completed fixture %d: %v", index, err)
		}
		// Give the synthetic completion events a strict order regardless
		// of the host clock resolution.
		lease.completed.Store(int64(index + 1))
		if index == 0 {
			oldestID = id
		}
		latestID = id
	}
	oldest, err := broker.get(oldestID)
	if oldest != nil {
		oldest.mu.Unlock()
	}
	if !errors.Is(err, errInvalidLease) {
		t.Fatalf("oldest receipt exceeded retention bound: %v", err)
	}
	replay, err := broker.commit(t.Context(), latestID)
	if err != nil || replay.Name != "saved.txt" {
		t.Fatalf("latest receipt missing: %+v, %v", replay, err)
	}
	for index := range transferMaxActive {
		lease := &transferLease{}
		if index < 4 {
			lease.charge = transferMaxBytes
		}
		if _, err := broker.save(lease); err != nil {
			t.Fatalf("admit active fixture %d: %v", index, err)
		}
		if index == 3 {
			if _, err := broker.save(&transferLease{charge: 1}); err == nil {
				t.Fatal("admitted upload after staged bytes reached capacity")
			}
		}
	}
	if _, err := broker.save(&transferLease{}); err == nil {
		t.Fatal("admitted transfer after active leases reached capacity")
	}
}
