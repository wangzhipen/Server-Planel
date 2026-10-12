package backupcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type Repository interface {
	ListArtifacts(context.Context, ArtifactFilter) ([]Artifact, error)
	GetArtifact(context.Context, string) (Artifact, error)
	SaveArtifact(context.Context, Artifact) error
	DeleteArtifact(context.Context, string) error
	ListPolicies(context.Context) ([]Policy, error)
	GetPolicy(context.Context, string) (Policy, error)
	SavePolicy(context.Context, Policy) error
	DeletePolicy(context.Context, string) error
	ListStorage(context.Context) ([]Storage, error)
	GetStorage(context.Context, string) (Storage, error)
	SaveBackupJob(context.Context, BackupJob) error
	GetBackupJob(context.Context, string) (BackupJob, error)
	ListBackupJobs(context.Context) ([]BackupJob, error)
	FindBackupJobByIdempotency(context.Context, string, string) (BackupJob, error)
	SaveRestoreJob(context.Context, RestoreJob) error
	GetRestoreJob(context.Context, string) (RestoreJob, error)
	ListRestoreJobs(context.Context) ([]RestoreJob, error)
	FindRestoreJobByIdempotency(context.Context, string, string) (RestoreJob, error)
}

type artifactLocker interface {
	TryLockArtifact(context.Context, string) (bool, error)
	UnlockArtifact(context.Context, string) error
}

type artifactOwnerLocker interface {
	TryLockArtifactOwned(context.Context, string, string) (bool, error)
	UnlockArtifactOwned(context.Context, string, string) error
}

// stateCompareSavers close the cancellation/finalization race at the domain
// boundary. The base Repository stays compatible with older test adapters;
// the built-in stores use these methods for conditional state transitions.
type artifactStateCompareSaver interface {
	SaveArtifactIfState(context.Context, Artifact, ArtifactState) (bool, error)
}

type backupJobStateCompareSaver interface {
	SaveBackupJobIfState(context.Context, BackupJob, ArtifactState) (bool, error)
}

type restoreJobStateCompareSaver interface {
	SaveRestoreJobIfState(context.Context, RestoreJob, RestoreState) (bool, error)
}

type lockedArtifactDeleter interface {
	DeleteLockedArtifact(context.Context, string) error
}

// restoreRollbackClaimer makes the restore rollback decision idempotent across
// concurrent panel workers. Implementations must claim before a rollback task
// is created and release only when task creation fails.
type restoreRollbackClaimer interface {
	ClaimRestoreRollback(context.Context, string, string, time.Time) (bool, error)
	ReleaseRestoreRollback(context.Context, string, string) error
}

type MemoryRepository struct {
	mu             sync.RWMutex
	artifacts      map[string]Artifact
	policies       map[string]Policy
	storage        map[string]Storage
	backupJobs     map[string]BackupJob
	restores       map[string]RestoreJob
	rollbackClaims map[string]string
}

func NewMemoryRepository(root string) *MemoryRepository {
	return &MemoryRepository{artifacts: map[string]Artifact{}, policies: map[string]Policy{}, storage: map[string]Storage{"local": {ID: "local", Name: "本地存储", Kind: StorageLocal, Root: root, Enabled: true}}, backupJobs: map[string]BackupJob{}, restores: map[string]RestoreJob{}, rollbackClaims: map[string]string{}}
}

func (r *MemoryRepository) ListArtifacts(_ context.Context, filter ArtifactFilter) ([]Artifact, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]Artifact, 0, len(r.artifacts))
	for _, item := range r.artifacts {
		if filter.HostID != "" && item.HostID != filter.HostID || filter.Kind != "" && item.Source.Kind != filter.Kind || filter.State != "" && item.State != filter.State {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	start := filter.Offset
	if start < 0 {
		start = 0
	}
	if start >= len(items) {
		return []Artifact{}, nil
	}
	items = items[start:]
	if filter.Limit > 0 && len(items) > filter.Limit {
		items = items[:filter.Limit]
	}
	return items, nil
}
func (r *MemoryRepository) GetArtifact(_ context.Context, id string) (Artifact, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.artifacts[id]
	if !ok {
		return Artifact{}, ErrNotFound
	}
	return item, nil
}
func (r *MemoryRepository) SaveArtifact(_ context.Context, item Artifact) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.artifacts[item.ID] = item
	return nil
}
func (r *MemoryRepository) SaveArtifactIfState(_ context.Context, item Artifact, expected ArtifactState) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.artifacts[item.ID]
	if !ok {
		return false, ErrNotFound
	}
	if current.State != expected {
		return false, nil
	}
	r.artifacts[item.ID] = item
	return true, nil
}
func (r *MemoryRepository) DeleteArtifact(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.artifacts[id]; !ok {
		return ErrNotFound
	}
	if r.artifacts[id].Locked {
		return ErrArtifactLocked
	}
	delete(r.artifacts, id)
	return nil
}
func (r *MemoryRepository) DeleteLockedArtifact(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.artifacts[id]
	if !ok {
		return ErrNotFound
	}
	if !item.Locked {
		return ErrArtifactLocked
	}
	delete(r.artifacts, id)
	return nil
}
func (r *MemoryRepository) TryLockArtifact(_ context.Context, id string) (bool, error) {
	return r.TryLockArtifactOwned(context.Background(), id, "legacy")
}
func (r *MemoryRepository) TryLockArtifactOwned(_ context.Context, id, owner string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.artifacts[id]
	if !ok {
		return false, ErrNotFound
	}
	if item.Locked {
		return false, nil
	}
	item.Locked, item.LockOwner = true, owner
	acquired := time.Now().UTC()
	item.LockAcquiredAt = &acquired
	r.artifacts[id] = item
	return true, nil
}
func (r *MemoryRepository) UnlockArtifact(_ context.Context, id string) error {
	return r.UnlockArtifactOwned(context.Background(), id, "legacy")
}
func (r *MemoryRepository) UnlockArtifactOwned(_ context.Context, id, owner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.artifacts[id]
	if !ok {
		return ErrNotFound
	}
	if item.Locked && item.LockOwner != "" && item.LockOwner != owner {
		return ErrArtifactLocked
	}
	item.Locked, item.LockOwner, item.LockAcquiredAt = false, "", nil
	r.artifacts[id] = item
	return nil
}
func (r *MemoryRepository) ListPolicies(_ context.Context) ([]Policy, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]Policy, 0, len(r.policies))
	for _, item := range r.policies {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}
func (r *MemoryRepository) GetPolicy(_ context.Context, id string) (Policy, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.policies[id]
	if !ok {
		return Policy{}, ErrNotFound
	}
	return item, nil
}
func (r *MemoryRepository) SavePolicy(_ context.Context, item Policy) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.policies[item.ID] = item
	return nil
}
func (r *MemoryRepository) DeletePolicy(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.policies[id]; !ok {
		return ErrNotFound
	}
	delete(r.policies, id)
	return nil
}
func (r *MemoryRepository) ListStorage(_ context.Context) ([]Storage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]Storage, 0, len(r.storage))
	for _, item := range r.storage {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}
func (r *MemoryRepository) GetStorage(_ context.Context, id string) (Storage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.storage[id]
	if !ok {
		return Storage{}, ErrNotFound
	}
	return item, nil
}
func (r *MemoryRepository) SaveBackupJob(_ context.Context, item BackupJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.backupJobs == nil {
		r.backupJobs = map[string]BackupJob{}
	}
	r.backupJobs[item.ID] = item
	return nil
}
func (r *MemoryRepository) SaveBackupJobIfState(_ context.Context, item BackupJob, expected ArtifactState) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.backupJobs[item.ID]
	if !ok {
		return false, ErrNotFound
	}
	if current.State != expected {
		return false, nil
	}
	r.backupJobs[item.ID] = item
	return true, nil
}
func (r *MemoryRepository) GetBackupJob(_ context.Context, id string) (BackupJob, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.backupJobs[id]
	if !ok {
		return BackupJob{}, ErrNotFound
	}
	return item, nil
}
func (r *MemoryRepository) ListBackupJobs(_ context.Context) ([]BackupJob, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]BackupJob, 0, len(r.backupJobs))
	for _, item := range r.backupJobs {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].UpdatedAt.After(items[j].UpdatedAt) })
	return items, nil
}
func (r *MemoryRepository) FindBackupJobByIdempotency(_ context.Context, userID, key string) (BackupJob, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, item := range r.backupJobs {
		if item.UserID == userID && key != "" && item.IdempotencyKey == key {
			return item, nil
		}
	}
	return BackupJob{}, ErrNotFound
}
func (r *MemoryRepository) SaveRestoreJob(_ context.Context, item RestoreJob) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.restores[item.ID] = item
	return nil
}
func (r *MemoryRepository) SaveRestoreJobIfState(_ context.Context, item RestoreJob, expected RestoreState) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.restores[item.ID]
	if !ok {
		return false, ErrNotFound
	}
	if current.State != expected {
		return false, nil
	}
	r.restores[item.ID] = item
	return true, nil
}
func (r *MemoryRepository) GetRestoreJob(_ context.Context, id string) (RestoreJob, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.restores[id]
	if !ok {
		return RestoreJob{}, ErrNotFound
	}
	return item, nil
}
func (r *MemoryRepository) ListRestoreJobs(_ context.Context) ([]RestoreJob, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]RestoreJob, 0, len(r.restores))
	for _, item := range r.restores {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].UpdatedAt.After(items[j].UpdatedAt) })
	return items, nil
}
func (r *MemoryRepository) FindRestoreJobByIdempotency(_ context.Context, userID, key string) (RestoreJob, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, item := range r.restores {
		if item.UserID == userID && key != "" && item.IdempotencyKey == key {
			return item, nil
		}
	}
	return RestoreJob{}, ErrNotFound
}

func (r *MemoryRepository) ClaimRestoreRollback(_ context.Context, restoreJobID, taskID string, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rollbackClaims == nil {
		r.rollbackClaims = map[string]string{}
	}
	if existing, ok := r.rollbackClaims[restoreJobID]; ok {
		return existing == taskID, nil
	}
	r.rollbackClaims[restoreJobID] = taskID
	return true, nil
}

func (r *MemoryRepository) ReleaseRestoreRollback(_ context.Context, restoreJobID, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.rollbackClaims[restoreJobID]; ok && existing == taskID {
		delete(r.rollbackClaims, restoreJobID)
	}
	return nil
}

type SQLiteRepository struct {
	DB      *sql.DB
	initErr error
	// postgres selects PostgreSQL placeholder rebinding for the shared SQL.
	postgres bool
}

type backupRowScanner interface {
	Scan(dest ...any) error
}

func NewSQLiteRepository(db *sql.DB, localRoot string) *SQLiteRepository {
	r := &SQLiteRepository{DB: db}
	if db == nil {
		r.initErr = ErrUnavailable
		return r
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS v88_backup_storage (id TEXT PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL, root TEXT NOT NULL, enabled INTEGER NOT NULL, created_at TEXT NOT NULL); CREATE TABLE IF NOT EXISTS v88_backup_artifacts (id TEXT PRIMARY KEY, name TEXT NOT NULL, source_json TEXT NOT NULL, host_id TEXT NOT NULL, policy_id TEXT NOT NULL, storage_id TEXT NOT NULL, path TEXT NOT NULL, format TEXT NOT NULL, size INTEGER NOT NULL, checksum TEXT NOT NULL, created_at TEXT NOT NULL, expires_at TEXT, state TEXT NOT NULL, verification TEXT NOT NULL, manifest_version TEXT NOT NULL, metadata_json TEXT NOT NULL, locked INTEGER NOT NULL DEFAULT 0, lock_owner TEXT NOT NULL DEFAULT '', lock_acquired_at TEXT NOT NULL DEFAULT ''); CREATE INDEX IF NOT EXISTS v88_backup_artifacts_created ON v88_backup_artifacts(created_at DESC); CREATE TABLE IF NOT EXISTS v88_backup_policies (id TEXT PRIMARY KEY, name TEXT NOT NULL, source_json TEXT NOT NULL, storage_id TEXT NOT NULL, schedule TEXT NOT NULL, cron TEXT NOT NULL, retention_count INTEGER NOT NULL, max_age_days INTEGER NOT NULL, enabled INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL); CREATE TABLE IF NOT EXISTS v88_backup_jobs (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, task_id TEXT NOT NULL, artifact_id TEXT NOT NULL, source_json TEXT NOT NULL, storage_id TEXT NOT NULL, policy_id TEXT NOT NULL, plan_id TEXT NOT NULL, state TEXT NOT NULL, progress INTEGER NOT NULL, cancellable INTEGER NOT NULL, attempt INTEGER NOT NULL, retry_of TEXT NOT NULL DEFAULT '', idempotency_key TEXT NOT NULL DEFAULT '', payload_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL); CREATE INDEX IF NOT EXISTS v88_backup_jobs_updated ON v88_backup_jobs(updated_at DESC); CREATE TABLE IF NOT EXISTS v88_restore_jobs (id TEXT PRIMARY KEY, artifact_id TEXT NOT NULL, safety_artifact_id TEXT NOT NULL DEFAULT '', task_id TEXT NOT NULL, plan_id TEXT NOT NULL, target_path TEXT NOT NULL, target_database TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, progress INTEGER NOT NULL, cancellable INTEGER NOT NULL, error TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, reliability_json TEXT NOT NULL DEFAULT '{}')`); err != nil {
		r.initErr = err
		return r
	}
	for _, query := range []string{`CREATE UNIQUE INDEX IF NOT EXISTS v88_backup_jobs_idempotency ON v88_backup_jobs(user_id,idempotency_key) WHERE idempotency_key <> ''`, `CREATE UNIQUE INDEX IF NOT EXISTS v88_restore_jobs_idempotency ON v88_restore_jobs(json_extract(reliability_json,'$.userId'),json_extract(reliability_json,'$.idempotencyKey')) WHERE json_extract(reliability_json,'$.idempotencyKey') IS NOT NULL AND json_extract(reliability_json,'$.idempotencyKey') <> ''`, `CREATE TABLE IF NOT EXISTS v88_restore_rollback_claims (restore_job_id TEXT PRIMARY KEY, task_id TEXT NOT NULL, created_at TEXT NOT NULL)`} {
		if _, err := db.Exec(query); err != nil {
			r.initErr = err
			return r
		}
	}
	for _, migrate := range []func(*sql.DB) error{ensureArtifactLockColumns, ensureRestoreSafetyColumn, ensureRestoreTargetDatabaseColumn, ensureRestoreReliabilityColumn} {
		if err := migrate(db); err != nil {
			r.initErr = err
			return r
		}
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM v88_backup_storage`).Scan(&count); err != nil {
		r.initErr = err
		return r
	}
	if count == 0 {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := db.Exec(`INSERT INTO v88_backup_storage(id,name,kind,root,enabled,created_at) VALUES(?,?,?,?,?,?)`, "local", "本地存储", StorageLocal, localRoot, 1, now); err != nil {
			r.initErr = err
		}
	}
	return r
}

// bind converts the shared repository's SQLite-compatible '?' placeholders to
// PostgreSQL's $n placeholders. SQL in this repository does not contain '?'
// inside quoted literals, so a sequential conversion is sufficient and keeps
// dialect handling at the repository boundary.
func (r *SQLiteRepository) bind(query string) string {
	if r == nil || !r.postgres || !strings.Contains(query, "?") {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	index := 0
	inSingle, inDouble := false, false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' && !inDouble {
			if inSingle && i+1 < len(query) && query[i+1] == '\'' {
				b.WriteByte(ch)
				b.WriteByte(query[i+1])
				i++
				continue
			}
			inSingle = !inSingle
			b.WriteByte(ch)
			continue
		}
		if ch == '"' && !inSingle {
			if inDouble && i+1 < len(query) && query[i+1] == '"' {
				b.WriteByte(ch)
				b.WriteByte(query[i+1])
				i++
				continue
			}
			inDouble = !inDouble
			b.WriteByte(ch)
			continue
		}
		if ch == '?' && !inSingle && !inDouble {
			index++
			b.WriteString(fmt.Sprintf("$%d", index))
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func (r *SQLiteRepository) ready() error {
	if r == nil || r.DB == nil {
		return ErrUnavailable
	}
	return r.initErr
}

// Ready reports whether the repository completed schema creation and
// migrations. It is intentionally small so the service/readiness boundary can
// check the same state used by every repository operation.
func (r *SQLiteRepository) Ready() error {
	return r.ready()
}

type backupJobRecord struct {
	Job            BackupJob `json:"job"`
	UserID         string    `json:"userId"`
	IdempotencyKey string    `json:"idempotencyKey,omitempty"`
}

type restoreJobRecord struct {
	Job            RestoreJob `json:"job"`
	UserID         string     `json:"userId"`
	Force          bool       `json:"force"`
	IdempotencyKey string     `json:"idempotencyKey,omitempty"`
}

func boolValue(value bool) int {
	if value {
		return 1
	}
	return 0
}
func parseTime(value string) time.Time {
	result, _ := time.Parse(time.RFC3339Nano, value)
	return result
}
func timestampString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case time.Time:
		return typed.UTC().Format(time.RFC3339Nano)
	case []byte:
		return string(typed)
	case string:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}
func encodeJSON(value any) string { data, _ := json.Marshal(value); return string(data) }

func scanArtifact(scanner backupRowScanner) (Artifact, error) {
	var item Artifact
	var source, metadata, created string
	var expires, acquired any
	var locked int
	if err := scanner.Scan(&item.ID, &item.Name, &source, &item.HostID, &item.PolicyID, &item.StorageID, &item.Path, &item.Format, &item.Size, &item.Checksum, &created, &expires, &item.State, &item.Verification, &item.ManifestVersion, &metadata, &locked, &item.LockOwner, &acquired); err != nil {
		return Artifact{}, err
	}
	if err := json.Unmarshal([]byte(source), &item.Source); err != nil {
		return Artifact{}, err
	}
	if err := json.Unmarshal([]byte(metadata), &item.Metadata); err != nil {
		return Artifact{}, err
	}
	item.CreatedAt = parseTime(created)
	if value := timestampString(expires); value != "" {
		value := parseTime(value)
		item.ExpiresAt = &value
	}
	item.Locked = locked != 0
	if value := timestampString(acquired); value != "" {
		value := parseTime(value)
		item.LockAcquiredAt = &value
	}
	return item, nil
}

func (r *SQLiteRepository) ListArtifacts(ctx context.Context, filter ArtifactFilter) ([]Artifact, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	query := `SELECT id,name,source_json,host_id,policy_id,storage_id,path,format,size,checksum,created_at,expires_at,state,verification,manifest_version,metadata_json,locked,lock_owner,lock_acquired_at FROM v88_backup_artifacts WHERE 1=1`
	args := []any{}
	if filter.HostID != "" {
		query += ` AND host_id=?`
		args = append(args, filter.HostID)
	}
	if filter.Kind != "" {
		query += ` AND source_json LIKE ?`
		args = append(args, `%"kind":"`+string(filter.Kind)+`"%`)
	}
	if filter.State != "" {
		query += ` AND state=?`
		args = append(args, filter.State)
	}
	query += ` ORDER BY created_at DESC LIMIT ? OFFSET ?`
	limit := filter.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	args = append(args, limit)
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, offset)
	rows, err := r.DB.QueryContext(ctx, r.bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Artifact{}
	for rows.Next() {
		item, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (r *SQLiteRepository) GetArtifact(ctx context.Context, id string) (Artifact, error) {
	if err := r.ready(); err != nil {
		return Artifact{}, err
	}
	row := r.DB.QueryRowContext(ctx, r.bind(`SELECT id,name,source_json,host_id,policy_id,storage_id,path,format,size,checksum,created_at,expires_at,state,verification,manifest_version,metadata_json,locked,lock_owner,lock_acquired_at FROM v88_backup_artifacts WHERE id=?`), id)
	item, err := scanArtifact(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Artifact{}, ErrNotFound
	}
	return item, err
}
func (r *SQLiteRepository) SaveArtifact(ctx context.Context, item Artifact) error {
	if err := r.ready(); err != nil {
		return err
	}
	_, err := r.DB.ExecContext(ctx, r.bind(`INSERT INTO v88_backup_artifacts(id,name,source_json,host_id,policy_id,storage_id,path,format,size,checksum,created_at,expires_at,state,verification,manifest_version,metadata_json,locked,lock_owner,lock_acquired_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET state=excluded.state,verification=excluded.verification,path=excluded.path,format=excluded.format,manifest_version=excluded.manifest_version,size=excluded.size,checksum=excluded.checksum,metadata_json=excluded.metadata_json,locked=excluded.locked,lock_owner=excluded.lock_owner,lock_acquired_at=excluded.lock_acquired_at`), item.ID, item.Name, encodeJSON(item.Source), item.HostID, item.PolicyID, item.StorageID, item.Path, item.Format, item.Size, item.Checksum, item.CreatedAt.UTC().Format(time.RFC3339Nano), r.optionalTime(item.ExpiresAt), item.State, item.Verification, item.ManifestVersion, encodeJSON(item.Metadata), boolValue(item.Locked), item.LockOwner, r.optionalTime(item.LockAcquiredAt))
	return err
}
func (r *SQLiteRepository) SaveArtifactIfState(ctx context.Context, item Artifact, expected ArtifactState) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	result, err := r.DB.ExecContext(ctx, r.bind(`UPDATE v88_backup_artifacts SET state=?,verification=?,path=?,format=?,manifest_version=?,size=?,checksum=?,metadata_json=?,locked=?,lock_owner=?,lock_acquired_at=? WHERE id=? AND state=?`), item.State, item.Verification, item.Path, item.Format, item.ManifestVersion, item.Size, item.Checksum, encodeJSON(item.Metadata), boolValue(item.Locked), item.LockOwner, r.optionalTime(item.LockAcquiredAt), item.ID, expected)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if affected == 1 {
		return true, nil
	}
	if _, err := r.GetArtifact(ctx, item.ID); err != nil {
		return false, err
	}
	return false, nil
}
func (r *SQLiteRepository) DeleteArtifact(ctx context.Context, id string) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.DB.ExecContext(ctx, r.bind(`DELETE FROM v88_backup_artifacts WHERE id=? AND locked=0`), id)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		item, getErr := r.GetArtifact(ctx, id)
		if getErr == nil && item.Locked {
			return ErrArtifactLocked
		}
		return ErrNotFound
	}
	return nil
}
func (r *SQLiteRepository) DeleteLockedArtifact(ctx context.Context, id string) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.DB.ExecContext(ctx, r.bind(`DELETE FROM v88_backup_artifacts WHERE id=? AND locked=1`), id)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 1 {
		return nil
	}
	if _, err := r.GetArtifact(ctx, id); err != nil {
		return err
	}
	return ErrArtifactLocked
}
func (r *SQLiteRepository) TryLockArtifact(ctx context.Context, id string) (bool, error) {
	return r.TryLockArtifactOwned(ctx, id, "legacy")
}
func (r *SQLiteRepository) TryLockArtifactOwned(ctx context.Context, id, owner string) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	acquiredAt := time.Now().UTC()
	result, err := r.DB.ExecContext(ctx, r.bind(`UPDATE v88_backup_artifacts SET locked=1,lock_owner=?,lock_acquired_at=? WHERE id=? AND locked=0`), owner, r.optionalTime(&acquiredAt), id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 1 {
		return true, nil
	}
	if _, err := r.GetArtifact(ctx, id); err != nil {
		return false, err
	}
	return false, nil
}
func (r *SQLiteRepository) UnlockArtifact(ctx context.Context, id string) error {
	return r.UnlockArtifactOwned(ctx, id, "legacy")
}
func (r *SQLiteRepository) UnlockArtifactOwned(ctx context.Context, id, owner string) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.DB.ExecContext(ctx, r.bind(`UPDATE v88_backup_artifacts SET locked=0,lock_owner='',lock_acquired_at=? WHERE id=? AND (locked=0 OR lock_owner=?)`), r.optionalTime(nil), id, owner)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		if _, getErr := r.GetArtifact(ctx, id); getErr != nil {
			return getErr
		}
		return ErrArtifactLocked
	}
	return nil
}
func formatOptionalTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

// optionalTime keeps SQLite's historical empty-string representation while
// sending SQL NULL for nullable timestamptz columns on PostgreSQL.
func (r *SQLiteRepository) optionalTime(value *time.Time) any {
	if value == nil && r != nil && r.postgres {
		return nil
	}
	return formatOptionalTime(value)
}
func (r *SQLiteRepository) ListPolicies(ctx context.Context) ([]Policy, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.DB.QueryContext(ctx, r.bind(`SELECT id,name,source_json,storage_id,schedule,cron,retention_count,max_age_days,enabled,created_at,updated_at FROM v88_backup_policies ORDER BY name`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Policy{}
	for rows.Next() {
		var p Policy
		var source, created, updated string
		var enabled int
		if err := rows.Scan(&p.ID, &p.Name, &source, &p.StorageID, &p.Schedule, &p.Cron, &p.RetentionCount, &p.MaxAgeDays, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(source), &p.Source); err != nil {
			return nil, err
		}
		p.Enabled = enabled != 0
		p.CreatedAt = parseTime(created)
		p.UpdatedAt = parseTime(updated)
		result = append(result, p)
	}
	return result, rows.Err()
}
func (r *SQLiteRepository) GetPolicy(ctx context.Context, id string) (Policy, error) {
	items, err := r.ListPolicies(ctx)
	if err != nil {
		return Policy{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return Policy{}, ErrNotFound
}
func (r *SQLiteRepository) SavePolicy(ctx context.Context, p Policy) error {
	if err := r.ready(); err != nil {
		return err
	}
	_, err := r.DB.ExecContext(ctx, r.bind(`INSERT INTO v88_backup_policies(id,name,source_json,storage_id,schedule,cron,retention_count,max_age_days,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,source_json=excluded.source_json,storage_id=excluded.storage_id,schedule=excluded.schedule,cron=excluded.cron,retention_count=excluded.retention_count,max_age_days=excluded.max_age_days,enabled=excluded.enabled,updated_at=excluded.updated_at`), p.ID, p.Name, encodeJSON(p.Source), p.StorageID, p.Schedule, p.Cron, p.RetentionCount, p.MaxAgeDays, boolValue(p.Enabled), p.CreatedAt.UTC().Format(time.RFC3339Nano), p.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return err
}
func (r *SQLiteRepository) DeletePolicy(ctx context.Context, id string) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.DB.ExecContext(ctx, r.bind(`DELETE FROM v88_backup_policies WHERE id=?`), id)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return ErrNotFound
	}
	return nil
}
func (r *SQLiteRepository) ListStorage(ctx context.Context) ([]Storage, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.DB.QueryContext(ctx, r.bind(`SELECT id,name,kind,root,enabled FROM v88_backup_storage ORDER BY name`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Storage{}
	for rows.Next() {
		var s Storage
		var enabled int
		if err := rows.Scan(&s.ID, &s.Name, &s.Kind, &s.Root, &enabled); err != nil {
			return nil, err
		}
		s.Enabled = enabled != 0
		result = append(result, s)
	}
	return result, rows.Err()
}
func (r *SQLiteRepository) GetStorage(ctx context.Context, id string) (Storage, error) {
	items, err := r.ListStorage(ctx)
	if err != nil {
		return Storage{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return Storage{}, ErrNotFound
}
func (r *SQLiteRepository) SaveBackupJob(ctx context.Context, j BackupJob) error {
	if err := r.ready(); err != nil {
		return err
	}
	record := backupJobRecord{Job: j, UserID: j.UserID, IdempotencyKey: j.IdempotencyKey}
	_, err := r.DB.ExecContext(ctx, r.bind(`INSERT INTO v88_backup_jobs(id,user_id,task_id,artifact_id,source_json,storage_id,policy_id,plan_id,state,progress,cancellable,attempt,retry_of,idempotency_key,payload_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET task_id=excluded.task_id,artifact_id=excluded.artifact_id,state=excluded.state,progress=excluded.progress,cancellable=excluded.cancellable,attempt=excluded.attempt,retry_of=excluded.retry_of,idempotency_key=excluded.idempotency_key,payload_json=excluded.payload_json,updated_at=excluded.updated_at`), j.ID, j.UserID, j.TaskID, j.ArtifactID, encodeJSON(j.Source), j.StorageID, j.PolicyID, j.PlanID, j.State, j.Progress, boolValue(j.Cancellable), j.Attempt, j.RetryOf, j.IdempotencyKey, encodeJSON(record), j.CreatedAt.UTC().Format(time.RFC3339Nano), j.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return err
}
func (r *SQLiteRepository) SaveBackupJobIfState(ctx context.Context, j BackupJob, expected ArtifactState) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	record := backupJobRecord{Job: j, UserID: j.UserID, IdempotencyKey: j.IdempotencyKey}
	result, err := r.DB.ExecContext(ctx, r.bind(`UPDATE v88_backup_jobs SET task_id=?,artifact_id=?,state=?,progress=?,cancellable=?,attempt=?,retry_of=?,idempotency_key=?,payload_json=?,updated_at=? WHERE id=? AND state=?`), j.TaskID, j.ArtifactID, j.State, j.Progress, boolValue(j.Cancellable), j.Attempt, j.RetryOf, j.IdempotencyKey, encodeJSON(record), j.UpdatedAt.UTC().Format(time.RFC3339Nano), j.ID, expected)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if affected == 1 {
		return true, nil
	}
	if _, err := r.GetBackupJob(ctx, j.ID); err != nil {
		return false, err
	}
	return false, nil
}
func (r *SQLiteRepository) GetBackupJob(ctx context.Context, id string) (BackupJob, error) {
	if err := r.ready(); err != nil {
		return BackupJob{}, err
	}
	var j BackupJob
	var source, payload, created, updated string
	var cancellable int
	err := r.DB.QueryRowContext(ctx, r.bind(`SELECT id,user_id,task_id,artifact_id,source_json,storage_id,policy_id,plan_id,state,progress,cancellable,attempt,retry_of,idempotency_key,payload_json,created_at,updated_at FROM v88_backup_jobs WHERE id=?`), id).Scan(&j.ID, &j.UserID, &j.TaskID, &j.ArtifactID, &source, &j.StorageID, &j.PolicyID, &j.PlanID, &j.State, &j.Progress, &cancellable, &j.Attempt, &j.RetryOf, &j.IdempotencyKey, &payload, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return BackupJob{}, ErrNotFound
	}
	if err != nil {
		return BackupJob{}, err
	}
	if json.Unmarshal([]byte(source), &j.Source) != nil {
		return BackupJob{}, ErrInvalid
	}
	var record backupJobRecord
	if json.Unmarshal([]byte(payload), &record) == nil {
		j = record.Job
		j.UserID, j.IdempotencyKey = record.UserID, record.IdempotencyKey
	}
	j.Cancellable = cancellable != 0
	j.CreatedAt, j.UpdatedAt = parseTime(created), parseTime(updated)
	return j, nil
}
func (r *SQLiteRepository) ListBackupJobs(ctx context.Context) ([]BackupJob, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.DB.QueryContext(ctx, r.bind(`SELECT id FROM v88_backup_jobs ORDER BY updated_at DESC`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []BackupJob{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		item, err := r.GetBackupJob(ctx, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (r *SQLiteRepository) FindBackupJobByIdempotency(ctx context.Context, userID, key string) (BackupJob, error) {
	if err := r.ready(); err != nil {
		return BackupJob{}, err
	}
	var id string
	err := r.DB.QueryRowContext(ctx, r.bind(`SELECT id FROM v88_backup_jobs WHERE user_id=? AND idempotency_key=? ORDER BY updated_at DESC LIMIT 1`), userID, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return BackupJob{}, ErrNotFound
	}
	if err != nil {
		return BackupJob{}, err
	}
	return r.GetBackupJob(ctx, id)
}
func (r *SQLiteRepository) SaveRestoreJob(ctx context.Context, j RestoreJob) error {
	if err := r.ready(); err != nil {
		return err
	}
	record := restoreJobRecord{Job: j, UserID: j.UserID, Force: j.Force, IdempotencyKey: j.IdempotencyKey}
	_, err := r.DB.ExecContext(ctx, r.bind(`INSERT INTO v88_restore_jobs(id,artifact_id,safety_artifact_id,task_id,plan_id,target_path,target_database,state,progress,cancellable,error,created_at,updated_at,reliability_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET safety_artifact_id=excluded.safety_artifact_id,task_id=excluded.task_id,target_database=excluded.target_database,state=excluded.state,progress=excluded.progress,cancellable=excluded.cancellable,error=excluded.error,reliability_json=excluded.reliability_json,updated_at=excluded.updated_at`), j.ID, j.ArtifactID, j.SafetyArtifactID, j.TaskID, j.PlanID, j.TargetPath, j.TargetDatabase, j.State, j.Progress, boolValue(j.Cancellable), j.Error, j.CreatedAt.UTC().Format(time.RFC3339Nano), j.UpdatedAt.UTC().Format(time.RFC3339Nano), encodeJSON(record))
	return err
}
func (r *SQLiteRepository) SaveRestoreJobIfState(ctx context.Context, j RestoreJob, expected RestoreState) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	record := restoreJobRecord{Job: j, UserID: j.UserID, Force: j.Force, IdempotencyKey: j.IdempotencyKey}
	result, err := r.DB.ExecContext(ctx, r.bind(`UPDATE v88_restore_jobs SET safety_artifact_id=?,task_id=?,target_database=?,state=?,progress=?,cancellable=?,error=?,reliability_json=?,updated_at=? WHERE id=? AND state=?`), j.SafetyArtifactID, j.TaskID, j.TargetDatabase, j.State, j.Progress, boolValue(j.Cancellable), j.Error, encodeJSON(record), j.UpdatedAt.UTC().Format(time.RFC3339Nano), j.ID, expected)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if affected == 1 {
		return true, nil
	}
	if _, err := r.GetRestoreJob(ctx, j.ID); err != nil {
		return false, err
	}
	return false, nil
}
func (r *SQLiteRepository) GetRestoreJob(ctx context.Context, id string) (RestoreJob, error) {
	if err := r.ready(); err != nil {
		return RestoreJob{}, err
	}
	var j RestoreJob
	var created, updated, reliability string
	var cancellable int
	err := r.DB.QueryRowContext(ctx, r.bind(`SELECT id,artifact_id,safety_artifact_id,task_id,plan_id,target_path,target_database,state,progress,cancellable,error,created_at,updated_at,reliability_json FROM v88_restore_jobs WHERE id=?`), id).Scan(&j.ID, &j.ArtifactID, &j.SafetyArtifactID, &j.TaskID, &j.PlanID, &j.TargetPath, &j.TargetDatabase, &j.State, &j.Progress, &cancellable, &j.Error, &created, &updated, &reliability)
	if errors.Is(err, sql.ErrNoRows) {
		return RestoreJob{}, ErrNotFound
	}
	if err != nil {
		return RestoreJob{}, err
	}
	j.Cancellable = cancellable != 0
	var record restoreJobRecord
	if json.Unmarshal([]byte(reliability), &record) == nil {
		j = record.Job
		j.UserID, j.Force, j.IdempotencyKey = record.UserID, record.Force, record.IdempotencyKey
		j.Cancellable = cancellable != 0
	}
	j.CreatedAt = parseTime(created)
	j.UpdatedAt = parseTime(updated)
	return j, nil
}

func (r *SQLiteRepository) ListRestoreJobs(ctx context.Context) ([]RestoreJob, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.DB.QueryContext(ctx, r.bind(`SELECT id FROM v88_restore_jobs ORDER BY updated_at DESC`))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []RestoreJob{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		item, err := r.GetRestoreJob(ctx, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (r *SQLiteRepository) FindRestoreJobByIdempotency(ctx context.Context, userID, key string) (RestoreJob, error) {
	if err := r.ready(); err != nil {
		return RestoreJob{}, err
	}
	rows, err := r.ListRestoreJobs(ctx)
	if err != nil {
		return RestoreJob{}, err
	}
	for _, item := range rows {
		if item.UserID == userID && key != "" && item.IdempotencyKey == key {
			return item, nil
		}
	}
	return RestoreJob{}, ErrNotFound
}

func (r *SQLiteRepository) ClaimRestoreRollback(ctx context.Context, restoreJobID, taskID string, now time.Time) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	if strings.TrimSpace(restoreJobID) == "" || strings.TrimSpace(taskID) == "" {
		return false, ErrInvalid
	}
	result, err := r.DB.ExecContext(ctx, r.bind(`INSERT INTO v88_restore_rollback_claims(restore_job_id,task_id,created_at) VALUES(?,?,?) ON CONFLICT(restore_job_id) DO NOTHING`), restoreJobID, taskID, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

func (r *SQLiteRepository) ReleaseRestoreRollback(ctx context.Context, restoreJobID, taskID string) error {
	if err := r.ready(); err != nil {
		return err
	}
	_, err := r.DB.ExecContext(ctx, r.bind(`DELETE FROM v88_restore_rollback_claims WHERE restore_job_id=? AND task_id=?`), restoreJobID, taskID)
	return err
}

func ensureRestoreSafetyColumn(db *sql.DB) error {
	return ensureColumn(db, "v88_restore_jobs", "safety_artifact_id", "TEXT NOT NULL DEFAULT ''")
}

func ensureRestoreTargetDatabaseColumn(db *sql.DB) error {
	return ensureColumn(db, "v88_restore_jobs", "target_database", "TEXT NOT NULL DEFAULT ''")
}

func ensureRestoreReliabilityColumn(db *sql.DB) error {
	return ensureColumn(db, "v88_restore_jobs", "reliability_json", "TEXT NOT NULL DEFAULT '{}'")
}

func ensureArtifactLockColumns(db *sql.DB) error {
	if err := ensureColumn(db, "v88_backup_artifacts", "lock_owner", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return ensureColumn(db, "v88_backup_artifacts", "lock_acquired_at", "TEXT NOT NULL DEFAULT ''")
}

func ensureColumn(db *sql.DB, table, column, definition string) error {
	if db == nil {
		return ErrUnavailable
	}
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition)
	return err
}

func newID() string { return uuid.NewString() }

var _ = strings.TrimSpace
