package automation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

const defaultSyncPageSize = 100
const maximumSyncPageSize = 512

type SyncPlanRequest struct {
	Source      WorkspaceFolder `json:"source"`
	Destination WorkspaceFolder `json:"destination"`
}

type SyncPlanStatus struct {
	ID            string           `json:"plan_id"`
	State         string           `json:"state"`
	Endpoints     SyncPlanRequest  `json:"endpoints"`
	Scanned       int64            `json:"scanned"`
	ReusedDigests int64            `json:"reused_digests"`
	Counts        map[string]int64 `json:"counts,omitempty"`
	Outcomes      map[string]int64 `json:"outcomes,omitempty"`
	Bytes         int64            `json:"transfer_bytes"`
	KeepBothBytes int64            `json:"keep_both_bytes,omitempty"`
	KeepBothFiles int64            `json:"keep_both_files,omitempty"`
	KeepBoth      bool             `json:"keep_both,omitempty"`
	Complete      bool             `json:"complete"`
	Problem       string           `json:"problem,omitempty"`
}

type SyncPlanItem struct {
	Path        string            `json:"path"`
	Kind        string            `json:"kind"`
	State       string            `json:"state"`
	Bytes       int64             `json:"bytes"`
	Outcome     string            `json:"outcome,omitempty"`
	OperationID library.UndoToken `json:"operation_id,omitempty"`
	UndoToken   library.UndoToken `json:"undo_token,omitempty"`
	Problem     string            `json:"problem,omitempty"`
}

type SyncPlanPage struct {
	Items      []SyncPlanItem `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

type syncPlanRecord struct {
	ID                     string
	Endpoints              SyncPlanRequest
	Server, Account, Grant string
	FromID, ToID           string
	FromRules, ToRules     string
	Scope                  string
	Policy                 library.TransferPolicy
}

type syncStoredPlan struct {
	syncPlanRecord
	state, problem  string
	scanned, reused int64
	keepBoth        bool
}

type syncStoredItem struct {
	SyncPlanItem
	source, destination                                  string
	sourceID, parent, parentID, destinationID, appliedID string
}

type syncPlanStore struct {
	db *sqlite.DB
}

var errSyncPlanMissing = errors.New("receipt_missing")

func openSyncPlanStore(ctx context.Context, stateDir string) (*syncPlanStore, error) {
	directory := filepath.Join(stateDir, "sync")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(directory, "plans.sqlite"), sqlite.OpenOptions{})
	if err != nil {
		return nil, err
	}
	for _, statement := range []string{
		"PRAGMA journal_mode=WAL", "PRAGMA temp_store=FILE", "PRAGMA cache_size=-8192",
		`CREATE TABLE IF NOT EXISTS sync_plans (
			id TEXT PRIMARY KEY, owner TEXT NOT NULL, scope TEXT NOT NULL, body BLOB NOT NULL,
			state TEXT NOT NULL, problem TEXT NOT NULL DEFAULT '', scanned INTEGER NOT NULL DEFAULT 0,
			reused INTEGER NOT NULL DEFAULT 0, keep_both INTEGER NOT NULL DEFAULT 0, touched INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS sync_observations (
			plan TEXT NOT NULL REFERENCES sync_plans(id) ON DELETE CASCADE, side INTEGER NOT NULL,
			path TEXT NOT NULL, folded TEXT NOT NULL, parent TEXT NOT NULL, kind TEXT NOT NULL,
			bytes INTEGER NOT NULL, digest TEXT NOT NULL, identity TEXT NOT NULL, stamp TEXT NOT NULL,
			problem TEXT NOT NULL, PRIMARY KEY(plan,side,path)) WITHOUT ROWID`,
		`CREATE INDEX IF NOT EXISTS sync_observation_fold ON sync_observations(plan,side,folded)`,
		`CREATE TABLE IF NOT EXISTS sync_items (
			plan TEXT NOT NULL REFERENCES sync_plans(id) ON DELETE CASCADE, path TEXT NOT NULL,
			kind TEXT NOT NULL, comparison TEXT NOT NULL, bytes INTEGER NOT NULL, source_digest TEXT NOT NULL,
			destination_digest TEXT NOT NULL, source_identity TEXT NOT NULL, parent TEXT NOT NULL,
			parent_identity TEXT NOT NULL, destination_identity TEXT NOT NULL, applied_identity TEXT NOT NULL DEFAULT '',
			outcome TEXT NOT NULL DEFAULT '', operation TEXT NOT NULL DEFAULT '', undo TEXT NOT NULL DEFAULT '',
			problem TEXT NOT NULL, PRIMARY KEY(plan,path)) WITHOUT ROWID`,
		`CREATE TABLE IF NOT EXISTS sync_baselines (
			scope TEXT NOT NULL, path TEXT NOT NULL, digest TEXT NOT NULL,
			PRIMARY KEY(scope,path)) WITHOUT ROWID`,
		"UPDATE sync_plans SET state='paused',problem='operation_interrupted' WHERE state='running'",
		"UPDATE sync_plans SET state='failed',problem='operation_interrupted' WHERE state='comparing'",
	} {
		if _, err := db.Query(ctx, statement); err != nil {
			return nil, errors.Join(err, db.Close())
		}
	}
	return &syncPlanStore{db}, nil
}

func (s *syncPlanStore) add(ctx context.Context, plan syncPlanRecord) error {
	body, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	results, err := s.db.Transaction(ctx, []sqlite.Statement{
		{SQL: `DELETE FROM sync_plans WHERE owner=? AND id IN (
			SELECT id FROM sync_plans WHERE owner=? AND state IN ('complete','failed','canceled','ready')
			ORDER BY touched DESC LIMIT -1 OFFSET 7)`, Args: []any{plan.Account, plan.Account}},
		{SQL: `INSERT INTO sync_plans(id, owner, scope, body, state, touched) SELECT ?,?,?,?,'comparing',?
			WHERE (SELECT count(*) FROM sync_plans WHERE owner=?)<8`,
			Args: []any{plan.ID, plan.Account, plan.Scope, body, time.Now().Unix(), plan.Account}},
	})
	if err == nil && results[1].Changes != 1 {
		err = errors.New("resource_exhausted")
	}
	return err
}

func (s *syncPlanStore) get(ctx context.Context, id, owner string) (syncStoredPlan, error) {
	rows, err := s.db.Query(ctx, "SELECT body,state,problem,scanned,reused,keep_both FROM sync_plans WHERE id=? AND owner=?", id, owner)
	if err != nil {
		return syncStoredPlan{}, err
	}
	if len(rows.Values) != 1 {
		return syncStoredPlan{}, errSyncPlanMissing
	}
	row := rows.Values[0]
	plan := syncStoredPlan{state: row[1].(string), problem: row[2].(string), scanned: row[3].(int64),
		reused: row[4].(int64), keepBoth: row[5].(int64) != 0}
	err = json.Unmarshal(row[0].([]byte), &plan.syncPlanRecord)
	return plan, err
}

func (s *syncPlanStore) state(ctx context.Context, id, state, problem string) error {
	_, err := s.db.Execute(ctx, "UPDATE sync_plans SET state=?,problem=?,touched=? WHERE id=? AND state<>'canceled'",
		state, problem, time.Now().Unix(), id)
	return err
}

func (s *syncPlanStore) observations(ctx context.Context, id string, side int, rows []library.SyncObservation) error {
	batch := make([]sqlite.Statement, 0, len(rows)+1)
	reused := 0
	for _, row := range rows {
		parent := path.Dir(row.Path)
		if parent == "." {
			parent = ""
		}
		batch = append(batch, sqlite.Statement{SQL: "INSERT INTO sync_observations VALUES(?,?,?,?,?,?,?,?,?,?,?)",
			Args: []any{id, side, row.Path, strings.ToLower(row.Path), parent, row.Kind, row.Size, row.Digest, row.Identity, row.Stamp, row.Problem}})
		if row.DigestUsed {
			reused++
		}
	}
	batch = append(batch, sqlite.Statement{SQL: "UPDATE sync_plans SET scanned=scanned+?,reused=reused+? WHERE id=?",
		Args: []any{len(rows), reused, id}})
	_, err := s.db.Transaction(ctx, batch)
	return err
}

func (s *syncPlanStore) priorPlan(ctx context.Context, scope, id string) (string, error) {
	rows, err := s.db.Query(ctx, `SELECT id FROM sync_plans WHERE scope=? AND id<>?
		AND state IN ('ready','running','paused','complete') ORDER BY touched DESC LIMIT 1`, scope, id)
	if err != nil || len(rows.Values) == 0 {
		return "", err
	}
	return rows.Values[0][0].(string), nil
}

func (s *syncPlanStore) digest(ctx context.Context, id string, side int, relative, stamp string) (string, error) {
	rows, err := s.db.Query(ctx, `SELECT digest FROM sync_observations
		WHERE plan=? AND side=? AND path=? AND stamp=? AND problem=''`, id, side, relative, stamp)
	if err != nil || len(rows.Values) == 0 {
		return "", err
	}
	return rows.Values[0][0].(string), nil
}

func (s *syncPlanStore) seal(ctx context.Context, plan syncPlanRecord) error {
	const differences = `INSERT INTO sync_items(plan,path,kind,comparison,bytes,source_digest,destination_digest,
		source_identity,parent,parent_identity,destination_identity,problem)
		SELECT s.plan,s.path,s.kind,
		CASE WHEN s.problem<>'' OR COALESCE(d.problem,'')<>'' THEN 'unknown'
		WHEN EXISTS(SELECT 1 FROM sync_observations x WHERE x.plan=s.plan AND x.side=0 AND x.folded=s.folded AND x.path<>s.path)
			OR EXISTS(SELECT 1 FROM sync_observations x WHERE x.plan=s.plan AND x.side=1 AND x.folded=s.folded AND x.path<>s.path)
			THEN 'case_conflict'
		WHEN d.path IS NULL THEN 'new'
		WHEN s.kind<>d.kind THEN 'conflict'
		WHEN s.kind='directory' OR s.digest=d.digest THEN 'identical'
		WHEN d.digest=b.digest THEN 'updated' ELSE 'conflict' END,
		s.bytes,s.digest,COALESCE(d.digest,''),s.identity,s.parent,
		CASE WHEN s.parent='' THEN ?2 ELSE COALESCE(p.identity,'') END,COALESCE(d.identity,''),
		COALESCE(NULLIF(s.problem,''),d.problem,'')
		FROM sync_observations s
		LEFT JOIN sync_observations d ON d.plan=s.plan AND d.side=1 AND d.path=s.path
		LEFT JOIN sync_observations p ON p.plan=s.plan AND p.side=1 AND p.path=s.parent AND p.kind='directory'
		LEFT JOIN sync_baselines b ON b.scope=?3 AND b.path=s.path
		WHERE s.plan=?1 AND s.side=0 AND EXISTS(SELECT 1 FROM sync_plans WHERE id=?1 AND state='ready')
		UNION ALL SELECT d.plan,d.path,d.kind,CASE WHEN d.problem<>'' THEN 'unknown' ELSE 'destination_only' END,
		d.bytes,'',d.digest,'',d.parent,'',d.identity,d.problem
		FROM sync_observations d WHERE d.plan=?1 AND d.side=1 AND EXISTS(SELECT 1 FROM sync_plans WHERE id=?1 AND state='ready') AND NOT EXISTS(
			SELECT 1 FROM sync_observations s WHERE s.plan=d.plan AND s.side=0 AND s.path=d.path)`
	results, err := s.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "UPDATE sync_plans SET state='ready',problem='',touched=? WHERE id=? AND state='comparing'",
			Args: []any{time.Now().Unix(), plan.ID}},
		{SQL: differences, Args: []any{plan.ID, plan.ToID, plan.Scope}},
		{SQL: `INSERT INTO sync_baselines(scope,path,digest)
			SELECT ?,path,source_digest FROM sync_items WHERE plan=? AND comparison='identical' AND kind='file'
			ON CONFLICT(scope,path) DO UPDATE SET digest=excluded.digest`, Args: []any{plan.Scope, plan.ID}},
	})
	if err == nil && results[0].Changes != 1 {
		err = errSyncCancel
	}
	return err
}

func (s *syncPlanStore) status(ctx context.Context, plan syncStoredPlan) (SyncPlanStatus, error) {
	status := SyncPlanStatus{ID: plan.ID, Endpoints: plan.Endpoints, State: plan.state, Problem: plan.problem,
		Scanned: plan.scanned, ReusedDigests: plan.reused, KeepBoth: plan.keepBoth, Counts: map[string]int64{}, Outcomes: map[string]int64{}}
	if plan.state == "comparing" || plan.state == "failed" {
		return status, nil
	}
	rows, err := s.db.Query(ctx, `SELECT comparison,outcome,count(*),total(bytes),kind
		FROM sync_items WHERE plan=? GROUP BY comparison,outcome,kind`, plan.ID)
	if err != nil {
		return status, err
	}
	for _, row := range rows.Values {
		class, outcome, count := row[0].(string), row[1].(string), row[2].(int64)
		status.Counts[class] += count
		if outcome != "" {
			status.Outcomes[outcome] += count
		}
		if class == "new" || class == "updated" {
			status.Bytes += int64(row[3].(float64))
		}
		if class == "conflict" && row[4].(string) == "file" {
			status.KeepBothFiles += count
			status.KeepBothBytes += int64(row[3].(float64))
		}
	}
	status.Complete = status.Counts["unknown"] == 0 && plan.state != "canceled"
	return status, nil
}

func syncPageStart(id, cursor string) (string, error) {
	if cursor == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(raw) > 8192 {
		return "", errors.New("invalid_request")
	}
	bound, after, ok := strings.Cut(string(raw), "\x00")
	if !ok || bound != id || after == "" || strings.ContainsRune(after, 0) {
		return "", errors.New("invalid_request")
	}
	return after, nil
}

func syncPageCursor(id, relative string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(id + "\x00" + relative))
}

const eligibleSyncItems = `comparison IN ('new','updated','conflict') AND outcome IN ('','running')`

func (s *syncPlanStore) eligibleSyncCount(ctx context.Context, id string, keepBoth bool) (int64, error) {
	rows, err := s.db.Query(ctx, `SELECT count(*) FROM sync_items WHERE plan=? AND `+eligibleSyncItems+
		` AND (comparison!='conflict' OR (? AND kind='file'))`, id, keepBoth)
	if err != nil {
		return 0, err
	}
	return rows.Values[0][0].(int64), nil
}

func (s *syncPlanStore) items(ctx context.Context, id, after, filter string, limit int) ([]syncStoredItem, error) {
	const fields = `SELECT path,kind,comparison,bytes,outcome,operation,undo,problem,
		source_digest,destination_digest,source_identity,parent,parent_identity,destination_identity,applied_identity
		FROM sync_items WHERE plan=? AND path>?`
	query, args := fields+` AND (?='' OR comparison=?) ORDER BY path LIMIT ?`, []any{id, after, filter, filter, limit}
	if filter == "eligible" {
		query = fields + " AND " + eligibleSyncItems + " ORDER BY path LIMIT ?"
		args = []any{id, after, limit}
	}
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out := make([]syncStoredItem, 0, len(rows.Values))
	for _, v := range rows.Values {
		out = append(out, syncStoredItem{
			SyncPlanItem: SyncPlanItem{Path: v[0].(string), Kind: v[1].(string), State: v[2].(string), Bytes: v[3].(int64),
				Outcome: v[4].(string), OperationID: library.UndoToken(v[5].(string)), UndoToken: library.UndoToken(v[6].(string)), Problem: v[7].(string)},
			source: v[8].(string), destination: v[9].(string), sourceID: v[10].(string), parent: v[11].(string),
			parentID: v[12].(string), destinationID: v[13].(string), appliedID: v[14].(string),
		})
	}
	return out, nil
}

func (s *syncPlanStore) appliedDirectory(ctx context.Context, id, relative string) (string, error) {
	rows, err := s.db.Query(ctx, "SELECT applied_identity FROM sync_items WHERE plan=? AND path=?", id, relative)
	if err != nil || len(rows.Values) == 0 {
		return "", err
	}
	return rows.Values[0][0].(string), nil
}

func (s *syncPlanStore) outcome(ctx context.Context, plan syncPlanRecord, item syncStoredItem, outcome, problem, applied string,
	receipt library.Receipt, advance bool) error {
	statements := []sqlite.Statement{{SQL: `UPDATE sync_items SET outcome=?,problem=?,applied_identity=?,operation=?,undo=?
		WHERE plan=? AND path=?`, Args: []any{outcome, problem, applied, string(receipt.OperationID), string(receipt.UndoToken), plan.ID, item.Path}}}
	if advance && item.source != "" {
		statements = append(statements, sqlite.Statement{SQL: `INSERT INTO sync_baselines VALUES(?,?,?)
			ON CONFLICT(scope,path) DO UPDATE SET digest=excluded.digest`, Args: []any{plan.Scope, item.Path, item.source}})
	}
	_, err := s.db.Transaction(ctx, statements)
	return err
}
