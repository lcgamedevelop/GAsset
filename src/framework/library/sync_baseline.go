package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

const syncBaselineDocuments = "gasset.framework.sync.baselines"

// SyncBaseline stores previously verified equal file digests in the workspace
// catalog. Its scope is selected by the caller from the stable endpoint IDs.
type SyncBaseline struct {
	session *Session
	scope   string
	buckets map[string]map[string]string
}

func NewSyncBaseline(session *Session, endpointIDs ...string) *SyncBaseline {
	if session == nil || session.Catalog == nil {
		return nil
	}
	data, _ := json.Marshal(endpointIDs)
	sum := sha256.Sum256(data)
	return &SyncBaseline{session: session, scope: hex.EncodeToString(sum[:]), buckets: make(map[string]map[string]string)}
}

func (b *SyncBaseline) Lookup(ctx context.Context, relative string) (string, error) {
	if b == nil {
		return "", nil
	}
	key := b.bucket(relative)
	values := b.buckets[key]
	if values == nil {
		end, err := b.session.BeginWork()
		if err != nil {
			return "", err
		}
		loaded, _, err := b.read(ctx, key)
		end()
		if err != nil {
			return "", err
		}
		b.buckets[key] = loaded
		values = loaded
	}
	return values[relative], nil
}

func (b *SyncBaseline) Record(ctx context.Context, verified map[string]string) error {
	if b == nil || len(verified) == 0 {
		return nil
	}
	end, err := b.session.BeginWork()
	if err != nil {
		return err
	}
	defer end()
	updates := make(map[string]map[string]string)
	for relative, digest := range verified {
		if !ValidTransferPath(relative) || relative == "" || len(digest) != 64 {
			return errors.New("invalid synchronization baseline proof")
		}
		key := b.bucket(relative)
		if updates[key] == nil {
			updates[key] = make(map[string]string)
		}
		updates[key][relative] = digest
	}
	for key, updated := range updates {
		for attempt := 0; ; attempt++ {
			values, revision, err := b.read(ctx, key)
			if err != nil {
				return err
			}
			for name, digest := range updated {
				values[name] = digest
			}
			body, err := json.Marshal(values)
			if err != nil {
				return err
			}
			err = b.session.Catalog.WritePluginDocument(ctx, syncBaselineDocuments, key, revision, body)
			if errors.Is(err, ErrPluginDocumentConflict) && attempt < 2 {
				continue
			}
			if err != nil {
				return err
			}
			b.buckets[key] = values
			break
		}
	}
	return nil
}

func (b *SyncBaseline) bucket(relative string) string {
	sum := sha256.Sum256([]byte(relative))
	return b.scope + "-" + hex.EncodeToString(sum[:1])
}

func (b *SyncBaseline) read(ctx context.Context, key string) (map[string]string, int64, error) {
	body, revision, err := b.session.Catalog.ReadPluginDocument(ctx, syncBaselineDocuments, key)
	values := make(map[string]string)
	if err == nil && len(body) != 0 {
		err = json.Unmarshal(body, &values)
		if values == nil {
			values = make(map[string]string)
		}
	}
	return values, revision, err
}
