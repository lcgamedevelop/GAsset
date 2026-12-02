package thumbnails

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const generatedStore = "generated"
const downloadedStore = "downloaded"

type cachedPreview struct {
	Info     sdk.Inspection
	Markers  []sourceMarker
	Revision string
}

type previewStore struct {
	db    *sqlite.DB
	space string
	pins  map[string]int
}

func (s *Service) openStore(ctx context.Context, space string) (*previewStore, *os.Root, error) {
	store := s.stores[space]
	directory, err := s.openCacheDirectory(filepath.Join("cache", "thumbnails", space), true)
	if err != nil {
		return nil, nil, err
	}
	if store != nil {
		return store, directory, nil
	}
	const filename = "index.sqlite"
	info, err := directory.Lstat(filename)
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("thumbnail index is not a regular file")
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		directory.Close()
		return nil, nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(directory.Name(), filename), sqlite.OpenOptions{})
	if err != nil {
		directory.Close()
		return nil, nil, err
	}
	for _, query := range []string{
		"PRAGMA foreign_keys=ON",
		"CREATE TABLE IF NOT EXISTS png (key TEXT PRIMARY KEY, bytes INTEGER NOT NULL, touched INTEGER NOT NULL)",
		`CREATE TABLE IF NOT EXISTS refs (id TEXT PRIMARY KEY, scope TEXT NOT NULL,
			content TEXT NOT NULL REFERENCES png(key) ON DELETE CASCADE, body BLOB NOT NULL, touched INTEGER NOT NULL)`,
		"CREATE INDEX IF NOT EXISTS refs_scope ON refs(scope, content)",
		"CREATE INDEX IF NOT EXISTS refs_content ON refs(content)",
	} {
		if _, err := db.Query(ctx, query); err != nil {
			directory.Close()
			db.Close()
			return nil, nil, err
		}
	}
	store = &previewStore{db: db, space: space, pins: make(map[string]int)}
	s.stores[space] = store
	return store, directory, nil
}

func readPNGFile(directory *os.Root, name string, bounds int) ([]byte, error) {
	info, err := directory.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > cacheItemLimit {
		return nil, errors.New("thumbnail cache entry is not a bounded regular file")
	}
	file, err := directory.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("thumbnail cache entry changed")
	}
	pixels, err := io.ReadAll(io.LimitReader(file, cacheItemLimit+1))
	if err != nil || !ValidPNG(pixels, bounds) {
		return nil, errors.New("thumbnail cache entry is invalid")
	}
	return pixels, nil
}

func (s *Service) lookupStored(ctx context.Context, space, alias string) (string, cachedPreview, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	store, dir, err := s.openStore(ctx, space)
	if err != nil {
		return "", cachedPreview{}, err
	}
	defer dir.Close()
	days := s.retention(space)
	rows, err := store.db.Query(ctx, "SELECT content, body FROM refs WHERE id=? AND touched>?", alias, s.now().Unix()-days*86400)
	if err != nil {
		return "", cachedPreview{}, err
	}
	if len(rows.Values) == 0 {
		return "", cachedPreview{}, fs.ErrNotExist
	}
	var entry cachedPreview
	err = json.Unmarshal(rows.Values[0][1].([]byte), &entry)
	return rows.Values[0][0].(string), entry, err
}

func (s *Service) readStored(ctx context.Context, space, content, alias string, bounds int) ([]byte, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	store, dir, err := s.openStore(ctx, space)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	now := s.now().Unix()
	cutoff := now - s.retention(space)*86400
	query := "SELECT key FROM png WHERE key=? AND touched>?"
	args := []any{content, cutoff}
	if alias != "" {
		query += " AND EXISTS (SELECT 1 FROM refs WHERE id=? AND content=? AND touched>?)"
		args = append(args, alias, content, cutoff)
	}
	rows, err := store.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	if len(rows.Values) != 1 {
		return nil, fs.ErrNotExist
	}
	pixels, err := readPNGFile(dir, content+".png", bounds)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	_, _ = store.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "UPDATE png SET touched=? WHERE key=?", Args: []any{now, content}},
		{SQL: "UPDATE refs SET touched=? WHERE id=? AND content=?", Args: []any{now, alias, content}},
	})
	return pixels, nil
}

func (s *Service) publishStored(ctx context.Context, space, scope, alias, content string, meta cachedPreview,
	pixels []byte, epoch uint64) error {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if space == generatedStore && s.cacheGenerations[scope] != epoch {
		return errors.New("thumbnail cache generation changed")
	}
	store, dir, err := s.openStore(ctx, space)
	if err != nil {
		return err
	}
	defer dir.Close()
	policy := s.Policy()
	budgetScope := scope
	if space == downloadedStore {
		budgetScope = ""
	}
	if _, err := store.prune(ctx, dir, budgetScope, content, policy.QuotaBytes-int64(len(pixels)), cacheItemCount-1, 0, false); err != nil {
		return err
	}
	if space == generatedStore {
		if _, err := store.prune(ctx, dir, "", content, MaxQuotaBytes, cacheItemCount-1, 0, false); err != nil {
			return err
		}
	}
	if _, err := readPNGFile(dir, content+".png", 256); err != nil {
		if err := library.ReplaceRootFileContext(ctx, dir, content+".png", func(file *os.File) error {
			_, err := file.Write(pixels)
			return err
		}); err != nil {
			return err
		}
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	now := s.now().Unix()
	_, err = store.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "INSERT INTO png VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET bytes=excluded.bytes,touched=excluded.touched",
			Args: []any{content, len(pixels), now}},
		{SQL: "INSERT INTO refs VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET content=excluded.content,body=excluded.body,touched=excluded.touched",
			Args: []any{alias, scope, content, body, now}},
		{SQL: "DELETE FROM refs WHERE scope=? AND id IN (SELECT id FROM refs WHERE scope=? ORDER BY touched DESC,id LIMIT -1 OFFSET ?)",
			Args: []any{scope, scope, cacheItemCount * 4}},
	})
	return err
}

// records lists physical objects once, optionally limited to one reference set.
func (store *previewStore) records(ctx context.Context, scope string) (sqlite.Rows, error) {
	if scope == "" {
		return store.db.Query(ctx, "SELECT key,bytes,touched FROM png ORDER BY touched,key")
	}
	return store.db.Query(ctx, `SELECT p.key,p.bytes,max(r.touched) AS last_used FROM png p
		JOIN refs r ON r.content=p.key WHERE r.scope=? GROUP BY p.key ORDER BY last_used,p.key`, scope)
}

func (store *previewStore) discard(ctx context.Context, dir *os.Root, scope, key string) (bool, error) {
	if scope != "" {
		if _, err := store.db.Execute(ctx, "DELETE FROM refs WHERE scope=? AND content=?", scope, key); err != nil {
			return false, err
		}
		rows, err := store.db.Query(ctx, "SELECT 1 FROM refs WHERE content=? LIMIT 1", key)
		if err != nil || len(rows.Values) != 0 {
			return false, err
		}
	}
	if err := dir.Remove(key + ".png"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	_, err := store.db.Execute(ctx, "DELETE FROM png WHERE key=?", key)
	return err == nil, err
}

func (store *previewStore) prune(ctx context.Context, dir *os.Root, scope, preserve string, bytes int64,
	count int, cutoff int64, all bool) (Cleanup, error) {
	rows, err := store.records(ctx, scope)
	if err != nil {
		return Cleanup{}, err
	}
	var total int64
	var objects int
	for _, row := range rows.Values {
		if row[0].(string) != preserve {
			total += row[1].(int64)
			objects++
		}
	}
	var result Cleanup
	for _, row := range rows.Values {
		key, size, touched := row[0].(string), row[1].(int64), row[2].(int64)
		if key == preserve || !all && touched > cutoff && total <= bytes && objects <= count {
			continue
		}
		if store.pins[key] > 0 {
			result.SkippedLeases++
			continue
		}
		removed, err := store.discard(ctx, dir, scope, key)
		if err != nil {
			return result, err
		}
		if removed {
			result.RemovedBytes += size
		}
		result.RemovedObjects++
		total -= size
		objects--
	}
	if !all && preserve != "" && (total > bytes || objects > count) {
		return result, errors.New("thumbnail exceeds the available cache budget")
	}
	return result, nil
}

func (s *Service) retention(space string) int64 {
	policy := s.Policy()
	if space == downloadedStore {
		return int64(policy.DownloadedRetentionDays)
	}
	return int64(policy.GeneratedRetentionDays)
}

func (s *Service) sweepStores(ctx context.Context) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	for _, space := range []string{generatedStore, downloadedStore} {
		store, dir, err := s.openStore(ctx, space)
		if err != nil {
			continue
		}
		cutoff := s.now().Unix() - s.retention(space)*86400
		quota := MaxQuotaBytes
		if space == downloadedStore {
			quota = s.Policy().QuotaBytes
		}
		_, _ = store.prune(ctx, dir, "", "", quota, cacheItemCount, cutoff, false)
		query := "DELETE FROM refs WHERE touched<=?"
		args := []any{cutoff}
		if len(store.pins) > 0 {
			query += " AND content NOT IN (?" + strings.Repeat(",?", len(store.pins)-1) + ")"
			for content := range store.pins {
				args = append(args, content)
			}
		}
		_, _ = store.db.Execute(ctx, query, args...)

		// A stopped writer can leave a published PNG without its transaction.
		files, err := cacheFiles(ctx, dir)
		if err == nil {
			rows, err := store.records(ctx, "")
			if err == nil {
				indexed := make(map[string]bool, len(rows.Values))
				for _, row := range rows.Values {
					key := row[0].(string)
					name := key + ".png"
					if _, statErr := dir.Lstat(name); errors.Is(statErr, fs.ErrNotExist) && store.pins[key] == 0 {
						_, _ = store.db.Execute(ctx, "DELETE FROM png WHERE key=?", key)
					}
					indexed[name] = true
				}
				for _, file := range files {
					if !indexed[file.Name()] {
						_ = dir.Remove(file.Name())
					}
				}
			}
		}
		dir.Close()
	}
	s.sweepLegacy(ctx, s.now().AddDate(0, 0, -int(s.retention(generatedStore))))
}

func (s *Service) sweepLegacy(ctx context.Context, cutoff time.Time) {
	dir, err := s.openCacheDirectory(filepath.Join("cache", "thumbnails", "workspaces"), false)
	if err != nil {
		return
	}
	defer dir.Close()
	folder, err := dir.Open(".")
	if err != nil {
		return
	}
	defer folder.Close()
	scopes, _ := folder.ReadDir(-1)
	for _, scope := range scopes {
		if !scope.IsDir() || ctx.Err() != nil {
			continue
		}
		owned, err := s.openWorkspaceCache(scope.Name(), false)
		if err != nil {
			continue
		}
		files, _ := cacheFiles(ctx, owned)
		for _, f := range files {
			if f.ModTime().Before(cutoff) && s.cacheLeases[scope.Name()][f.Name()] == 0 {
				_ = owned.Remove(f.Name())
			}
		}
		owned.Close()
	}
}

// DownloadedPreview represents a candidate. The caller must validate Revision
// with the current server grant before reading or refreshing its bytes.
func (s *Service) DownloadedPreview(ctx context.Context, binding string) string {
	_, meta, err := s.lookupStored(ctx, downloadedStore, keyOf(binding))
	if err != nil {
		return ""
	}
	return meta.Revision
}

func (s *Service) ReadDownloaded(ctx context.Context, binding, revision string) ([]byte, error) {
	alias := keyOf(binding)
	content, meta, err := s.lookupStored(ctx, downloadedStore, alias)
	if err != nil || meta.Revision != revision {
		return nil, fs.ErrNotExist
	}
	return s.readStored(ctx, downloadedStore, content, alias, 256)
}

func (s *Service) StoreDownloaded(ctx context.Context, binding, revision string, data []byte) error {
	if binding == "" || revision == "" || !ValidPNG(data, 256) {
		return errors.New("invalid downloaded thumbnail")
	}
	alias := keyOf(binding)
	return s.publishStored(ctx, downloadedStore, downloadedStore, alias, keyOf(string(data)),
		cachedPreview{Revision: revision}, data, 0)
}
