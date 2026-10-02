package appcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// InstanceRepository owns durable application instance state. It deliberately
// exposes configuration metadata, never secret values.
type InstanceRepository interface {
	Create(context.Context, AppInstance) (AppInstance, error)
	Get(context.Context, string) (AppInstance, error)
	FindByDeploymentTask(context.Context, string) (AppInstance, error)
	List(context.Context, string, string, string) ([]AppInstance, error)
	Update(context.Context, AppInstance) (AppInstance, error)
	Delete(context.Context, string) error
	SaveConfig(context.Context, string, string, any, bool) error
	DeleteConfig(context.Context, string, string) error
	LoadConfig(context.Context, string) (AppConfiguration, error)
	AddDeployment(context.Context, AppDeployment) (AppDeployment, error)
	ListDeployments(context.Context, string) ([]AppDeployment, error)
}

// TemplateRegistrar materializes the server-owned catalog row required by
// durable instance foreign keys. Callers can only register templates already
// returned by the trusted TemplateRepository; user input never reaches here.
type TemplateRegistrar interface {
	RegisterTemplate(context.Context, AppTemplate) error
}

// DeploymentStatusUpdater is optional so older injected repositories remain
// source compatible while durable repositories can reconcile task outcomes
// into the application deployment history.
type DeploymentStatusUpdater interface {
	UpdateDeploymentStatus(context.Context, string, string, string, string) error
}

// OperationLeaseStore coordinates destructive application operations across
// server processes. Implementations must claim atomically and may reclaim an
// expired lease after a crashed worker.
type OperationLeaseStore interface {
	ClaimOperation(context.Context, string, string, string, time.Time, time.Duration) (int64, error)
	ReleaseOperation(context.Context, string, string, int64) error
}

// SecretCipher is intentionally narrow so credentials encryption can be
// reused without coupling Application Center to credential record schemas.
type SecretCipher interface {
	EncryptSecret(string) (string, error)
	DecryptSecret(string) (string, error)
}

type SecretVault interface {
	Put(context.Context, string, string, string) error
	Get(context.Context, string, string) (string, error)
	DeleteKey(context.Context, string, string) error
	Keys(context.Context, string) ([]string, error)
	Delete(context.Context, string) error
}

type memoryInstanceRepository struct {
	mu          sync.RWMutex
	instances   map[string]AppInstance
	configs     map[string]map[string]memoryConfig
	deployments map[string][]AppDeployment
	leases      map[string]memoryOperationLease
}

type memoryConfig struct {
	value  any
	secret bool
}

type memoryOperationLease struct {
	owner     string
	operation string
	version   int64
	expiresAt time.Time
	updatedAt time.Time
}

func NewMemoryInstanceRepository() InstanceRepository {
	return &memoryInstanceRepository{instances: map[string]AppInstance{}, configs: map[string]map[string]memoryConfig{}, deployments: map[string][]AppDeployment{}, leases: map[string]memoryOperationLease{}}
}

func (r *memoryInstanceRepository) ClaimOperation(_ context.Context, instanceID, owner, operation string, now time.Time, ttl time.Duration) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	instanceID, owner, operation = strings.TrimSpace(instanceID), strings.TrimSpace(owner), strings.TrimSpace(operation)
	if instanceID == "" || owner == "" || operation == "" || ttl <= 0 {
		return 0, ErrInvalidConfiguration
	}
	if current, ok := r.leases[instanceID]; ok && current.expiresAt.After(now) && current.owner != owner {
		return 0, ErrConflict
	}
	version := int64(1)
	if current, ok := r.leases[instanceID]; ok {
		version = current.version + 1
	}
	r.leases[instanceID] = memoryOperationLease{owner: owner, operation: operation, version: version, expiresAt: now.Add(ttl), updatedAt: now}
	return version, nil
}

func (r *memoryInstanceRepository) ReleaseOperation(_ context.Context, instanceID, owner string, version int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	instanceID = strings.TrimSpace(instanceID)
	current, ok := r.leases[instanceID]
	if !ok {
		return nil
	}
	if current.owner != strings.TrimSpace(owner) || current.version != version {
		return ErrConflict
	}
	now := time.Now().UTC()
	r.leases[instanceID] = memoryOperationLease{version: version + 1, expiresAt: time.Time{}, updatedAt: now}
	return nil
}

func (r *memoryInstanceRepository) Create(_ context.Context, item AppInstance) (AppInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.TrimSpace(item.ID) == "" {
		item.ID = uuid.NewString()
	}
	if _, exists := r.instances[item.ID]; exists {
		return AppInstance{}, ErrConflict
	}
	if item.CreatedAt == "" {
		item.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if item.UpdatedAt == "" {
		item.UpdatedAt = item.CreatedAt
	}
	r.instances[item.ID] = cloneInstance(item)
	return cloneInstance(item), nil
}

func (r *memoryInstanceRepository) Get(_ context.Context, id string) (AppInstance, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.instances[strings.TrimSpace(id)]
	if !ok {
		return AppInstance{}, ErrInstanceNotFound
	}
	return cloneInstance(item), nil
}

func (r *memoryInstanceRepository) FindByDeploymentTask(_ context.Context, taskID string) (AppInstance, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, item := range r.instances {
		if item.DeploymentTaskID == strings.TrimSpace(taskID) {
			return cloneInstance(item), nil
		}
	}
	return AppInstance{}, ErrInstanceNotFound
}

func (r *memoryInstanceRepository) List(_ context.Context, hostID, status, category string) ([]AppInstance, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]AppInstance, 0, len(r.instances))
	for _, item := range r.instances {
		if hostID != "" && item.HostID != hostID || status != "" && item.Status != status {
			continue
		}
		// The memory seam does not own templates; category filtering is applied
		// by the service after it joins template metadata.
		_ = category
		result = append(result, cloneInstance(item))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].UpdatedAt > result[j].UpdatedAt })
	return result, nil
}

func (r *memoryInstanceRepository) Update(_ context.Context, item AppInstance) (AppInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.instances[item.ID]; !exists {
		return AppInstance{}, ErrInstanceNotFound
	}
	if item.UpdatedAt == "" {
		item.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	r.instances[item.ID] = cloneInstance(item)
	return cloneInstance(item), nil
}

func (r *memoryInstanceRepository) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.instances[id]; !exists {
		return ErrInstanceNotFound
	}
	delete(r.instances, id)
	delete(r.configs, id)
	delete(r.deployments, id)
	return nil
}

func (r *memoryInstanceRepository) SaveConfig(_ context.Context, instanceID, key string, value any, secret bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.instances[instanceID]; !exists {
		return ErrInstanceNotFound
	}
	if r.configs[instanceID] == nil {
		r.configs[instanceID] = map[string]memoryConfig{}
	}
	if secret {
		value = nil
	}
	r.configs[instanceID][key] = memoryConfig{value: value, secret: secret}
	return nil
}

func (r *memoryInstanceRepository) DeleteConfig(_ context.Context, instanceID, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.instances[instanceID]; !exists {
		return ErrInstanceNotFound
	}
	delete(r.configs[instanceID], key)
	return nil
}

func (r *memoryInstanceRepository) LoadConfig(_ context.Context, instanceID string) (AppConfiguration, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, exists := r.instances[instanceID]; !exists {
		return AppConfiguration{}, ErrInstanceNotFound
	}
	result := AppConfiguration{Values: map[string]any{}}
	for key, item := range r.configs[instanceID] {
		if item.secret {
			result.SecretKeys = append(result.SecretKeys, key)
		} else {
			result.Values[key] = item.value
		}
	}
	sort.Strings(result.SecretKeys)
	return result, nil
}

func (r *memoryInstanceRepository) AddDeployment(_ context.Context, item AppDeployment) (AppDeployment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.instances[item.InstanceID]; !exists {
		return AppDeployment{}, ErrInstanceNotFound
	}
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.CreatedAt == "" {
		item.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if item.UpdatedAt == "" {
		item.UpdatedAt = item.CreatedAt
	}
	r.deployments[item.InstanceID] = append(r.deployments[item.InstanceID], item)
	return item, nil
}

func (r *memoryInstanceRepository) ListDeployments(_ context.Context, instanceID string) ([]AppDeployment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, exists := r.instances[instanceID]; !exists {
		return nil, ErrInstanceNotFound
	}
	result := append([]AppDeployment(nil), r.deployments[instanceID]...)
	sort.Slice(result, func(i, j int) bool { return result[i].CreatedAt > result[j].CreatedAt })
	return result, nil
}

func (r *memoryInstanceRepository) UpdateDeploymentStatus(_ context.Context, instanceID, taskID, status, taskError string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.instances[instanceID]; !exists {
		return ErrInstanceNotFound
	}
	for index := range r.deployments[instanceID] {
		if r.deployments[instanceID][index].TaskID == strings.TrimSpace(taskID) {
			r.deployments[instanceID][index].Status = status
			r.deployments[instanceID][index].Error = taskError
			r.deployments[instanceID][index].UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			return nil
		}
	}
	return ErrInstanceNotFound
}

type SQLiteInstanceRepository struct {
	db       *sql.DB
	postgres bool
}

func NewSQLiteInstanceRepository(db *sql.DB) InstanceRepository {
	return &SQLiteInstanceRepository{db: db}
}

func (r *SQLiteInstanceRepository) RegisterTemplate(ctx context.Context, template AppTemplate) error {
	if r == nil || r.db == nil || strings.TrimSpace(template.ID) == "" || strings.TrimSpace(template.Slug) == "" || strings.TrimSpace(template.Name) == "" || strings.TrimSpace(template.RuntimeType) == "" {
		return ErrInvalidTemplate
	}
	metadata, err := json.Marshal(template)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `INSERT INTO app_templates (id,slug,name,description,category,publisher,official,runtime_type,metadata_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET slug=excluded.slug,name=excluded.name,description=excluded.description,category=excluded.category,publisher=excluded.publisher,official=excluded.official,runtime_type=excluded.runtime_type,metadata_json=excluded.metadata_json,updated_at=excluded.updated_at`, template.ID, template.Slug, template.Name, template.Description, template.Category, template.Publisher, template.Official, template.RuntimeType, string(metadata), now, now)
	if err != nil {
		return err
	}
	for _, version := range template.Versions {
		if strings.TrimSpace(version.Version) == "" || strings.TrimSpace(version.DeploymentID) == "" {
			return ErrInvalidTemplate
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO app_template_versions (template_id,version,release_notes,deployment_id,created_at) VALUES (?,?,?,?,?) ON CONFLICT(template_id,version) DO UPDATE SET release_notes=excluded.release_notes,deployment_id=excluded.deployment_id`, template.ID, version.Version, version.ReleaseNotes, version.DeploymentID, now)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *SQLiteInstanceRepository) ClaimOperation(ctx context.Context, instanceID, owner, operation string, now time.Time, ttl time.Duration) (int64, error) {
	instanceID, owner, operation = strings.TrimSpace(instanceID), strings.TrimSpace(owner), strings.TrimSpace(operation)
	if r == nil || r.db == nil || instanceID == "" || owner == "" || operation == "" || ttl <= 0 {
		return 0, ErrInvalidConfiguration
	}
	now = now.UTC()
	expires := now.Add(ttl)
	result, err := r.db.ExecContext(ctx, `INSERT INTO app_operation_leases (instance_id,owner,operation,version,lease_until,updated_at) VALUES (?,?,?,1,?,?) ON CONFLICT(instance_id) DO UPDATE SET owner=excluded.owner,operation=excluded.operation,version=app_operation_leases.version+1,lease_until=excluded.lease_until,updated_at=excluded.updated_at WHERE app_operation_leases.lease_until<=excluded.updated_at`, instanceID, owner, operation, expires.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, ErrConflict
	}
	var version int64
	if err := r.db.QueryRowContext(ctx, `SELECT version FROM app_operation_leases WHERE instance_id=? AND owner=?`, instanceID, owner).Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

func (r *SQLiteInstanceRepository) ReleaseOperation(ctx context.Context, instanceID, owner string, version int64) error {
	if r == nil || r.db == nil {
		return ErrInvalidConfiguration
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	// Release must be immediately reclaimable even when callers use a logical
	// clock (fixtures, retries, or recovered tasks). Using the wall clock for
	// lease_until could leave an explicitly released lease active until a
	// later wall-clock instant than the caller's next claim.
	expired := "0001-01-01T00:00:00Z"
	result, err := r.db.ExecContext(ctx, `UPDATE app_operation_leases SET owner='',operation='',version=version+1,lease_until=?,updated_at=? WHERE instance_id=? AND owner=? AND version=?`, expired, now, strings.TrimSpace(instanceID), strings.TrimSpace(owner), version)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrConflict
	}
	return nil
}

func (r *SQLiteInstanceRepository) Create(ctx context.Context, item AppInstance) (AppInstance, error) {
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if item.CreatedAt == "" {
		item.CreatedAt = now
	}
	if item.UpdatedAt == "" {
		item.UpdatedAt = item.CreatedAt
	}
	ports, err := json.Marshal(item.Ports)
	if err != nil {
		return AppInstance{}, err
	}
	volumes, err := json.Marshal(item.Volumes)
	if err != nil {
		return AppInstance{}, err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO app_instances (id,template_id,template_version,name,host_id,deployment_task_id,status,runtime_type,compose_project,compose_file,ports_json,volumes_json,health_status,health_reason,health_checked_at,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.ID, item.TemplateID, item.TemplateVersion, item.Name, item.HostID, nullIfEmpty(item.DeploymentTaskID), item.Status, item.RuntimeType, item.ComposeProject, item.ComposeFile, string(ports), string(volumes), item.Health.Status, item.Health.Reason, r.healthTimestamp(item.Health.CheckedAt), item.CreatedAt, item.UpdatedAt)
	if err != nil {
		return AppInstance{}, err
	}
	return item, nil
}

func (r *SQLiteInstanceRepository) Get(ctx context.Context, id string) (AppInstance, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id,template_id,template_version,name,host_id,COALESCE(deployment_task_id,''),status,runtime_type,compose_project,compose_file,ports_json,volumes_json,health_status,health_reason,health_checked_at,created_at,updated_at FROM app_instances WHERE id=?`, id)
	return scanInstance(row)
}

func (r *SQLiteInstanceRepository) FindByDeploymentTask(ctx context.Context, taskID string) (AppInstance, error) {
	row := r.db.QueryRowContext(ctx, `SELECT id,template_id,template_version,name,host_id,COALESCE(deployment_task_id,''),status,runtime_type,compose_project,compose_file,ports_json,volumes_json,health_status,health_reason,health_checked_at,created_at,updated_at FROM app_instances WHERE deployment_task_id=?`, strings.TrimSpace(taskID))
	return scanInstance(row)
}

func (r *SQLiteInstanceRepository) List(ctx context.Context, hostID, status, category string) ([]AppInstance, error) {
	query := `SELECT id,template_id,template_version,name,host_id,COALESCE(deployment_task_id,''),status,runtime_type,compose_project,compose_file,ports_json,volumes_json,health_status,health_reason,health_checked_at,created_at,updated_at FROM app_instances WHERE 1=1`
	args := []any{}
	if hostID != "" {
		query += " AND host_id=?"
		args = append(args, hostID)
	}
	if status != "" {
		query += " AND status=?"
		args = append(args, status)
	}
	// Category is joined with the trusted template registry in the service;
	// built-in templates are immutable source data and are not re-seeded into
	// this instance query on every migration.
	_ = category
	query += " ORDER BY updated_at DESC, id"
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []AppInstance{}
	for rows.Next() {
		item, scanErr := scanInstance(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *SQLiteInstanceRepository) Update(ctx context.Context, item AppInstance) (AppInstance, error) {
	ports, err := json.Marshal(item.Ports)
	if err != nil {
		return AppInstance{}, err
	}
	volumes, err := json.Marshal(item.Volumes)
	if err != nil {
		return AppInstance{}, err
	}
	if item.UpdatedAt == "" {
		item.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	result, err := r.db.ExecContext(ctx, `UPDATE app_instances SET template_version=?,name=?,deployment_task_id=?,status=?,runtime_type=?,compose_project=?,compose_file=?,ports_json=?,volumes_json=?,health_status=?,health_reason=?,health_checked_at=?,updated_at=? WHERE id=?`, item.TemplateVersion, item.Name, nullIfEmpty(item.DeploymentTaskID), item.Status, item.RuntimeType, item.ComposeProject, item.ComposeFile, string(ports), string(volumes), item.Health.Status, item.Health.Reason, r.healthTimestamp(item.Health.CheckedAt), item.UpdatedAt, item.ID)
	if err != nil {
		return AppInstance{}, err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return AppInstance{}, ErrInstanceNotFound
	}
	return item, nil
}

func (r *SQLiteInstanceRepository) healthTimestamp(value string) any {
	if r != nil && r.postgres {
		return nullIfEmpty(value)
	}
	// The SQLite fixture schema predates nullable health timestamps and stores
	// an empty text value. PostgreSQL stores the same unknown state as NULL.
	return strings.TrimSpace(value)
}

func (r *SQLiteInstanceRepository) Delete(ctx context.Context, id string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM app_instances WHERE id=?`, id)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return ErrInstanceNotFound
	}
	return nil
}

func (r *SQLiteInstanceRepository) SaveConfig(ctx context.Context, instanceID, key string, value any, secret bool) error {
	if secret {
		value = nil
	}
	encoded := ""
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		encoded = string(data)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO app_instance_configs (instance_id,key,value_json,is_secret,updated_at) VALUES (?,?,?,?,?) ON CONFLICT(instance_id,key) DO UPDATE SET value_json=excluded.value_json,is_secret=excluded.is_secret,updated_at=excluded.updated_at`, instanceID, key, encoded, boolInt(secret), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (r *SQLiteInstanceRepository) DeleteConfig(ctx context.Context, instanceID, key string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM app_instance_configs WHERE instance_id=? AND key=?`, instanceID, key)
	return err
}

func (r *SQLiteInstanceRepository) LoadConfig(ctx context.Context, instanceID string) (AppConfiguration, error) {
	if _, err := r.Get(ctx, instanceID); err != nil {
		return AppConfiguration{}, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT key,value_json,is_secret,updated_at FROM app_instance_configs WHERE instance_id=? ORDER BY key`, instanceID)
	if err != nil {
		return AppConfiguration{}, err
	}
	defer rows.Close()
	result := AppConfiguration{Values: map[string]any{}}
	for rows.Next() {
		var key, value, updated string
		var secret int
		if err := rows.Scan(&key, &value, &secret, &updated); err != nil {
			return AppConfiguration{}, err
		}
		if secret != 0 {
			result.SecretKeys = append(result.SecretKeys, key)
			continue
		}
		if value != "" {
			var decoded any
			if err := json.Unmarshal([]byte(value), &decoded); err != nil {
				return AppConfiguration{}, err
			}
			result.Values[key] = decoded
		}
		if updated > result.UpdatedAt {
			result.UpdatedAt = updated
		}
	}
	return result, rows.Err()
}

func (r *SQLiteInstanceRepository) AddDeployment(ctx context.Context, item AppDeployment) (AppDeployment, error) {
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if item.CreatedAt == "" {
		item.CreatedAt = now
	}
	if item.UpdatedAt == "" {
		item.UpdatedAt = item.CreatedAt
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO app_deployments (id,instance_id,task_id,operation,from_version,to_version,status,error,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`, item.ID, item.InstanceID, item.TaskID, item.Operation, item.FromVersion, item.ToVersion, item.Status, item.Error, item.CreatedAt, item.UpdatedAt)
	if err != nil {
		return AppDeployment{}, err
	}
	return item, nil
}

func (r *SQLiteInstanceRepository) ListDeployments(ctx context.Context, instanceID string) ([]AppDeployment, error) {
	if _, err := r.Get(ctx, instanceID); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id,instance_id,task_id,operation,from_version,to_version,status,error,created_at,updated_at FROM app_deployments WHERE instance_id=? ORDER BY created_at DESC,id`, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []AppDeployment{}
	for rows.Next() {
		var item AppDeployment
		if err := rows.Scan(&item.ID, &item.InstanceID, &item.TaskID, &item.Operation, &item.FromVersion, &item.ToVersion, &item.Status, &item.Error, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *SQLiteInstanceRepository) UpdateDeploymentStatus(ctx context.Context, instanceID, taskID, status, taskError string) error {
	if r == nil || r.db == nil || strings.TrimSpace(instanceID) == "" || strings.TrimSpace(taskID) == "" {
		return ErrInvalidConfiguration
	}
	result, err := r.db.ExecContext(ctx, `UPDATE app_deployments SET status=?,error=?,updated_at=? WHERE instance_id=? AND task_id=?`, status, taskError, time.Now().UTC().Format(time.RFC3339Nano), instanceID, taskID)
	if err != nil {
		return err
	}
	if count, countErr := result.RowsAffected(); countErr != nil {
		return countErr
	} else if count == 0 {
		return ErrInstanceNotFound
	}
	return nil
}

type rowScanner interface{ Scan(...any) error }

// nullableAppTimestamp accepts PostgreSQL timestamptz NULL/time.Time values as
// well as the text representation used by the SQLite fixture repository.
// Empty SQLite strings are treated as the same absent value as PostgreSQL NULL.
type nullableAppTimestamp struct {
	Time  time.Time
	Valid bool
}

func (timestamp *nullableAppTimestamp) Scan(source any) error {
	if timestamp == nil {
		return errors.New("cannot scan application timestamp into nil receiver")
	}
	if source == nil {
		timestamp.Time, timestamp.Valid = time.Time{}, false
		return nil
	}
	var parsed time.Time
	switch value := source.(type) {
	case time.Time:
		parsed = value
	case string:
		if strings.TrimSpace(value) == "" {
			timestamp.Time, timestamp.Valid = time.Time{}, false
			return nil
		}
		var err error
		parsed, err = parseAppTimestamp(value)
		if err != nil {
			return err
		}
	case []byte:
		if len(strings.TrimSpace(string(value))) == 0 {
			timestamp.Time, timestamp.Valid = time.Time{}, false
			return nil
		}
		var err error
		parsed, err = parseAppTimestamp(string(value))
		if err != nil {
			return err
		}
	default:
		return errors.New("unsupported application timestamp value")
	}
	timestamp.Time, timestamp.Valid = parsed, true
	return nil
}

func parseAppTimestamp(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, strings.TrimSpace(value)); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, errors.New("invalid application timestamp")
}

func scanInstance(row rowScanner) (AppInstance, error) {
	var item AppInstance
	var taskID, ports, volumes, healthStatus, healthReason string
	var checkedAt, createdAt, updatedAt nullableAppTimestamp
	if err := row.Scan(&item.ID, &item.TemplateID, &item.TemplateVersion, &item.Name, &item.HostID, &taskID, &item.Status, &item.RuntimeType, &item.ComposeProject, &item.ComposeFile, &ports, &volumes, &healthStatus, &healthReason, &checkedAt, &createdAt, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AppInstance{}, ErrInstanceNotFound
		}
		return AppInstance{}, err
	}
	if !createdAt.Valid || !updatedAt.Valid {
		return AppInstance{}, errors.New("application instance timestamp is missing")
	}
	item.DeploymentTaskID = taskID
	item.Health = AppHealth{Status: healthStatus, Reason: healthReason}
	if checkedAt.Valid {
		item.Health.CheckedAt = checkedAt.Time.UTC().Format(time.RFC3339Nano)
	}
	item.CreatedAt = createdAt.Time.UTC().Format(time.RFC3339Nano)
	item.UpdatedAt = updatedAt.Time.UTC().Format(time.RFC3339Nano)
	if err := json.Unmarshal([]byte(ports), &item.Ports); err != nil {
		return AppInstance{}, err
	}
	if err := json.Unmarshal([]byte(volumes), &item.Volumes); err != nil {
		return AppInstance{}, err
	}
	return item, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
func nullIfEmpty(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
