package k8s

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/google/uuid"
)

// Backup and restore (step 7). A backup holds a namespace's objects (the
// original text, Secrets included) and the data of its claims: databases
// are exported by the database itself, other volumes are packed with tar.
// Everything is compressed and encrypted by the panel with a per-backup
// key that the panel key seals. Data travels through the API server's
// exec stream and goes either to the backup center's folder or straight
// to an S3-compatible bucket, part by part.

func init() {
	schema = append(schema,
		`CREATE TABLE IF NOT EXISTS k8s_backups (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, created_at TEXT NOT NULL, data TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS k8s_backup_targets (id TEXT PRIMARY KEY, data TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS k8s_backup_schedules (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, data TEXT NOT NULL)`,
	)
	runners["backup"] = func(data json.RawMessage) (taskRunner, error) {
		var params backupParams
		err := json.Unmarshal(data, &params)
		return &backupRun{params: params}, err
	}
	runners["restore"] = func(data json.RawMessage) (taskRunner, error) {
		var params RestoreParams
		err := json.Unmarshal(data, &params)
		return &restoreRun{params: params}, err
	}
}

// BackupTarget is an S3-compatible bucket for backups.
type BackupTarget struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Endpoint  string    `json:"endpoint"`
	Region    string    `json:"region,omitempty"`
	Bucket    string    `json:"bucket"`
	Prefix    string    `json:"prefix,omitempty"`
	AccessKey string    `json:"accessKey"`
	PathStyle bool      `json:"pathStyle"`
	Sealed    string    `json:"sealed,omitempty"` // the secret key, sealed
	CreatedAt time.Time `json:"createdAt"`
}

// VolumeBackup is one claim in a backup.
type VolumeBackup struct {
	Claim        string   `json:"claim"`
	Method       string   `json:"method"` // tar | mysql | postgres | mongodb | redis
	File         string   `json:"file"`
	Size         int64    `json:"size"`
	Raw          int64    `json:"raw"` // bytes before compression
	StorageClass string   `json:"storageClass,omitempty"`
	Capacity     string   `json:"capacity,omitempty"`
	AccessModes  []string `json:"accessModes,omitempty"`
	Pod          string   `json:"pod,omitempty"`
	Container    string   `json:"container,omitempty"`
	Mount        string   `json:"mount,omitempty"`
	// Node runs Pod: a helper that must share a single-node volume with it
	// is placed there.
	Node string `json:"node,omitempty"`
	// Snapshot is the CSI VolumeSnapshot taken with it (see snapshots.go).
	Snapshot string `json:"snapshot,omitempty"`
}

// Backup is one backup.
type Backup struct {
	ID          string         `json:"id"`
	ClusterID   string         `json:"clusterId"`
	ClusterName string         `json:"clusterName"`
	Namespace   string         `json:"namespace"`
	Target      string         `json:"target"` // "local" or a target ID
	State       string         `json:"state"`  // running | done | failed
	Error       string         `json:"error,omitempty"`
	Quiesce     bool           `json:"quiesce"`
	Snapshot    bool           `json:"snapshot,omitempty"`
	Objects     int            `json:"objects"`
	Volumes     []VolumeBackup `json:"volumes"`
	Size        int64          `json:"size"`
	ScheduleID  string         `json:"scheduleId,omitempty"`
	TaskID      string         `json:"taskId,omitempty"`
	Key         string         `json:"key,omitempty"` // sealed; never sent out
	CreatedBy   string         `json:"createdBy"`
	CreatedAt   time.Time      `json:"createdAt"`
	FinishedAt  *time.Time     `json:"finishedAt,omitempty"`
}

// BackupSchedule backs a namespace up regularly and keeps the newest ones.
type BackupSchedule struct {
	ID         string    `json:"id"`
	ClusterID  string    `json:"clusterId"`
	Namespace  string    `json:"namespace"`
	Target     string    `json:"target"`
	EveryHours int       `json:"everyHours"`
	At         string    `json:"at,omitempty"` // HH:MM for daily or longer intervals
	Keep       int       `json:"keep"`
	Quiesce    bool      `json:"quiesce"`
	Snapshot   bool      `json:"snapshot,omitempty"`
	Enabled    bool      `json:"enabled"`
	LastRun    time.Time `json:"lastRun,omitempty"`
	// NextRun is when the schedule runs next (listed only, not stored).
	NextRun   *time.Time `json:"nextRun,omitempty"`
	CreatedBy string     `json:"createdBy"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

func (s Store) saveJSON(ctx context.Context, query string, args ...any) error {
	_, err := s.DB.ExecContext(ctx, query, args...)
	return err
}

func (s Store) saveBackup(ctx context.Context, backup Backup) error {
	data, _ := json.Marshal(backup)
	return s.saveJSON(ctx, `INSERT INTO k8s_backups (id,cluster_id,created_at,data) VALUES (?,?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data`,
		backup.ID, backup.ClusterID, backup.CreatedAt.UTC().Format(time.RFC3339Nano), string(data))
}

func (s Store) backups(ctx context.Context) ([]Backup, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM k8s_backups ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Backup{}
	for rows.Next() {
		var data string
		var backup Backup
		if rows.Scan(&data) == nil && json.Unmarshal([]byte(data), &backup) == nil {
			out = append(out, backup)
		}
	}
	return out, rows.Err()
}

func (s Store) backup(ctx context.Context, id string) (Backup, error) {
	var data string
	if err := s.DB.QueryRowContext(ctx, `SELECT data FROM k8s_backups WHERE id=?`, id).Scan(&data); err != nil {
		return Backup{}, ErrNotFound
	}
	var backup Backup
	return backup, json.Unmarshal([]byte(data), &backup)
}

func (s Store) targets(ctx context.Context) ([]BackupTarget, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM k8s_backup_targets`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BackupTarget{}
	for rows.Next() {
		var data string
		var target BackupTarget
		if rows.Scan(&data) == nil && json.Unmarshal([]byte(data), &target) == nil {
			out = append(out, target)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, rows.Err()
}

func (s Store) schedules(ctx context.Context) ([]BackupSchedule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM k8s_backup_schedules`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BackupSchedule{}
	for rows.Next() {
		var data string
		var schedule BackupSchedule
		if rows.Scan(&data) == nil && json.Unmarshal([]byte(data), &schedule) == nil {
			out = append(out, schedule)
		}
	}
	return out, rows.Err()
}

func (s Store) saveSchedule(ctx context.Context, schedule BackupSchedule) error {
	data, _ := json.Marshal(schedule)
	return s.saveJSON(ctx, `INSERT INTO k8s_backup_schedules (id,cluster_id,data) VALUES (?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data`, schedule.ID, schedule.ClusterID, string(data))
}

// ---- storage: the backup center's folder or an S3 bucket ----

type backupStore interface {
	create(ctx context.Context, name string) (io.WriteCloser, error)
	open(ctx context.Context, name string) (io.ReadCloser, error)
	remove(ctx context.Context, names []string) error
}

type localStore struct{ dir string }

func (l localStore) create(_ context.Context, name string) (io.WriteCloser, error) {
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(l.dir, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &guardedFile{File: file, dir: l.dir}, nil
}

// backupReserve is the free space a backup always leaves on the panel host:
// the panel's own database lives on the same disk.
const backupReserve = 512 << 20

// guardedFile stops a backup before it fills the disk, checking the free
// space every 64 MB written.
type guardedFile struct {
	*os.File
	dir     string
	written int64
}

func (g *guardedFile) Write(p []byte) (int, error) {
	if g.written/(64<<20) != (g.written+int64(len(p)))/(64<<20) {
		if free := freeBytes(g.dir); free >= 0 && free < backupReserve {
			return 0, fmt.Errorf("备份目录剩余空间不足 %d MB，已停止备份 / the backup folder is almost full", backupReserve>>20)
		}
	}
	n, err := g.File.Write(p)
	g.written += int64(n)
	return n, err
}

func (l localStore) open(_ context.Context, name string) (io.ReadCloser, error) {
	return os.Open(filepath.Join(l.dir, name))
}

func (l localStore) remove(_ context.Context, _ []string) error { return os.RemoveAll(l.dir) }

type bucketStore struct {
	target s3Target
	prefix string
}

func (b bucketStore) create(ctx context.Context, name string) (io.WriteCloser, error) {
	return b.target.create(ctx, b.prefix+"/"+name)
}

func (b bucketStore) open(ctx context.Context, name string) (io.ReadCloser, error) {
	return b.target.open(ctx, b.prefix+"/"+name)
}

func (b bucketStore) remove(ctx context.Context, names []string) error {
	var failed error
	for _, name := range names {
		if err := b.target.remove(ctx, b.prefix+"/"+name); err != nil {
			failed = err
		}
	}
	return failed
}

func (s *Service) storeFor(ctx context.Context, backup Backup) (backupStore, error) {
	if backup.Target == "" || backup.Target == "local" {
		if s.BackupRoot == "" {
			return nil, fmt.Errorf("%w: the backup folder is not configured", ErrUnavailable)
		}
		return localStore{dir: filepath.Join(s.BackupRoot, backup.ClusterID, backup.ID)}, nil
	}
	target, err := s.target(ctx, backup.Target)
	if err != nil {
		return nil, err
	}
	return bucketStore{target: target, prefix: "k8s/" + backup.ClusterID + "/" + backup.ID}, nil
}

func (s *Service) target(ctx context.Context, id string) (s3Target, error) {
	targets, err := s.Store.targets(ctx)
	if err != nil {
		return s3Target{}, err
	}
	for _, target := range targets {
		if target.ID == id {
			secret := ""
			if s.Open != nil {
				secret, err = s.Open(target.Sealed)
				if err != nil {
					return s3Target{}, err
				}
			}
			return s3Target{Endpoint: target.Endpoint, Region: target.Region, Bucket: target.Bucket, Prefix: target.Prefix, AccessKey: target.AccessKey, SecretKey: secret, PathStyle: target.PathStyle}, nil
		}
	}
	return s3Target{}, notFoundf("backup target %s", id)
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// SaveTarget adds or changes an S3 target after a test write.
func (s *Service) SaveTarget(ctx context.Context, user hosts.User, input BackupTarget, secretKey string) (BackupTarget, error) {
	if user.Role != RoleAdmin {
		return BackupTarget{}, ErrDenied
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Endpoint = strings.TrimSuffix(strings.TrimSpace(input.Endpoint), "/")
	input.Prefix = strings.Trim(strings.TrimSpace(input.Prefix), "/")
	if input.Name == "" || len(input.Name) > 64 || !bucketName.MatchString(input.Bucket) || strings.TrimSpace(input.AccessKey) == "" || strings.Contains(input.Prefix, "..") {
		return BackupTarget{}, ErrInvalid
	}
	targets, err := s.Store.targets(ctx)
	if err != nil {
		return BackupTarget{}, err
	}
	saved := BackupTarget{}
	for _, target := range targets {
		if target.ID == input.ID {
			saved = target
		}
	}
	if input.ID != "" && saved.ID == "" {
		return BackupTarget{}, ErrNotFound
	}
	if secretKey == "" {
		if saved.ID == "" {
			return BackupTarget{}, fmt.Errorf("%w: the secret key is required", ErrInvalid)
		}
		secretKey, err = s.Open(saved.Sealed)
		if err != nil {
			return BackupTarget{}, err
		}
	}
	probe := s3Target{Endpoint: input.Endpoint, Region: input.Region, Bucket: input.Bucket, Prefix: input.Prefix, AccessKey: input.AccessKey, SecretKey: secretKey, PathStyle: input.PathStyle}
	if _, err := probe.objectURL("x", nil); err != nil {
		return BackupTarget{}, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := probe.check(checkCtx); err != nil {
		return BackupTarget{}, fmt.Errorf("%w: the bucket cannot be written: %v", ErrInvalid, err)
	}
	if input.ID == "" {
		input.ID, input.CreatedAt = uuid.NewString(), s.now()
	} else {
		input.CreatedAt = saved.CreatedAt
	}
	if input.Sealed, err = s.Seal(secretKey); err != nil {
		return BackupTarget{}, err
	}
	data, _ := json.Marshal(input)
	if err := s.Store.saveJSON(ctx, `INSERT INTO k8s_backup_targets (id,data) VALUES (?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data`, input.ID, string(data)); err != nil {
		return BackupTarget{}, err
	}
	s.audit(ctx, user, "k8s.backup.target", Cluster{}, "success", input.Name+" "+input.Endpoint+"/"+input.Bucket)
	input.Sealed = ""
	return input, nil
}

// DeleteTarget removes an S3 target that no schedule uses.
func (s *Service) DeleteTarget(ctx context.Context, user hosts.User, id string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	schedules, _ := s.Store.schedules(ctx)
	for _, schedule := range schedules {
		if schedule.Target == id {
			return fmt.Errorf("%w: a backup schedule still uses this target", ErrInvalid)
		}
	}
	return s.Store.saveJSON(ctx, `DELETE FROM k8s_backup_targets WHERE id=?`, id)
}

// Targets lists the S3 targets without their secrets.
func (s *Service) Targets(ctx context.Context, user hosts.User) ([]BackupTarget, error) {
	if user.Role != RoleAdmin {
		return nil, ErrDenied
	}
	targets, err := s.Store.targets(ctx)
	for index := range targets {
		targets[index].Sealed = ""
	}
	return targets, err
}

// ---- writing and reading encrypted files ----

func newPassphrase() string {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	return hex.EncodeToString(key)
}

func (s *Service) passphrase(backup Backup) (string, error) {
	if s.Open == nil {
		return "", ErrUnavailable
	}
	return s.Open(backup.Key)
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(data []byte) (int, error) {
	n, err := c.w.Write(data)
	c.n += int64(n)
	return n, err
}

// writeFile stores what produce writes, gzipped and encrypted; it returns
// the stored size and the size before compression.
func (s *Service) writeFile(ctx context.Context, store backupStore, name, passphrase string, produce func(io.Writer) error) (int64, int64, error) {
	file, err := store.create(ctx, name)
	if err != nil {
		return 0, 0, err
	}
	stored := &countingWriter{w: file}
	reader, writer := io.Pipe()
	raw := &countingWriter{}
	produced := make(chan error, 1)
	go func() {
		zipper := gzip.NewWriter(writer)
		raw.w = zipper
		err := produce(raw)
		if closeErr := zipper.Close(); err == nil {
			err = closeErr
		}
		_ = writer.CloseWithError(err)
		produced <- err
	}()
	err = panelbackup.Encrypt(stored, reader, passphrase)
	_ = reader.CloseWithError(err)
	// The producer's own error wins (the reader may have taken it for EOF).
	if produceErr := <-produced; produceErr != nil {
		err = produceErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return stored.n, raw.n, err
}

// readFile decrypts and unzips a stored file into a temporary file whose
// size the restore commands need.
func (s *Service) readFile(ctx context.Context, store backupStore, name, passphrase string) (*os.File, int64, error) {
	source, err := store.open(ctx, name)
	if err != nil {
		return nil, 0, err
	}
	defer source.Close()
	temp, err := os.CreateTemp("", "sp-k8s-restore-*")
	if err != nil {
		return nil, 0, err
	}
	_ = os.Remove(temp.Name()) // deleted on close
	reader, writer := io.Pipe()
	go func() { _ = writer.CloseWithError(panelbackup.Decrypt(writer, source, passphrase)) }()
	unzipped, err := gzip.NewReader(reader)
	if err == nil {
		_, err = io.Copy(temp, unzipped)
	}
	_ = reader.CloseWithError(err)
	if err != nil {
		temp.Close()
		return nil, 0, fmt.Errorf("cannot read %s from the backup: %w", name, err)
	}
	size, _ := temp.Seek(0, io.SeekCurrent)
	_, err = temp.Seek(0, io.SeekStart)
	return temp, size, err
}

// ---- starting, listing, deleting ----

type backupParams struct {
	BackupID string `json:"backupId"`
}

// BackupInput starts a backup of a namespace.
type BackupInput struct {
	Namespace string
	Target    string
	Quiesce   bool
	// Snapshot also takes CSI snapshots where the storage supports them.
	Snapshot bool
	schedule string
}

// StartBackup backs a namespace up as a task (administrators: the backup
// holds Secrets).
func (s *Service) StartBackup(ctx context.Context, user hosts.User, clusterID string, input BackupInput) (Backup, Task, error) {
	if user.Role != RoleAdmin {
		return Backup{}, Task{}, ErrDenied
	}
	if !segment.MatchString(input.Namespace) {
		return Backup{}, Task{}, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Backup{}, Task{}, err
	}
	target := nonEmpty(input.Target, "local")
	if target != "local" {
		if _, err := s.target(ctx, target); err != nil {
			return Backup{}, Task{}, err
		}
	}
	if s.Seal == nil {
		return Backup{}, Task{}, ErrUnavailable
	}
	key, err := s.Seal(newPassphrase())
	if err != nil {
		return Backup{}, Task{}, err
	}
	backup := Backup{ID: uuid.NewString(), ClusterID: cluster.ID, ClusterName: cluster.Name, Namespace: input.Namespace, Target: target, State: "running", Quiesce: input.Quiesce, Snapshot: input.Snapshot,
		Volumes: []VolumeBackup{}, ScheduleID: input.schedule, Key: key, CreatedBy: user.ID, CreatedAt: s.now()}
	if err := s.Store.saveBackup(ctx, backup); err != nil {
		return Backup{}, Task{}, err
	}
	// A quiesced backup stops the project's workloads: nothing else may
	// change them meanwhile.
	task, err := s.startTask(ctx, user, cluster, "backup", "备份 "+input.Namespace+" "+backup.CreatedAt.Local().Format("01-02 15:04"), backupParams{BackupID: backup.ID}, input.Quiesce, namespaceLock(input.Namespace))
	if err != nil {
		backup.State, backup.Error = "failed", err.Error()
		_ = s.Store.saveBackup(ctx, backup)
		return backup, Task{}, err
	}
	backup.TaskID = task.ID
	_ = s.Store.saveBackup(ctx, backup)
	backup.Key = ""
	return backup, task, nil
}

// Backups lists every backup (administrators).
func (s *Service) Backups(ctx context.Context, user hosts.User) ([]Backup, error) {
	if user.Role != RoleAdmin {
		return nil, ErrDenied
	}
	backups, err := s.Store.backups(ctx)
	for index := range backups {
		backups[index].Key = ""
	}
	return backups, err
}

// DeleteBackup removes a backup's files and record.
func (s *Service) DeleteBackup(ctx context.Context, user hosts.User, id string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	backup, err := s.Store.backup(ctx, id)
	if err != nil {
		return err
	}
	if backup.State == "running" {
		return fmt.Errorf("%w: the backup is still running", ErrInvalid)
	}
	if err := s.removeBackup(ctx, backup); err != nil {
		return err
	}
	s.audit(ctx, user, "k8s.backup.delete", Cluster{ID: backup.ClusterID, Name: backup.ClusterName}, "success", backup.Namespace+" "+backup.CreatedAt.Format(time.RFC3339))
	return nil
}

func backupFiles(backup Backup) []string {
	files := []string{"objects.json.gz.enc"}
	for _, volume := range backup.Volumes {
		if volume.File != "" {
			files = append(files, volume.File)
		}
	}
	return files
}

func (s *Service) removeBackup(ctx context.Context, backup Backup) error {
	s.deleteSnapshots(ctx, backup)
	if store, err := s.storeFor(ctx, backup); err == nil {
		if err := store.remove(ctx, backupFiles(backup)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return s.Store.saveJSON(ctx, `DELETE FROM k8s_backups WHERE id=?`, backup.ID)
}

// ---- the backup task ----

type backupRun struct{ params backupParams }

func (b *backupRun) steps() []string {
	return []string{"检查存储和空间", "导出对象（含密钥原文，加密保存）", "备份数据（数据库导出或打包）", "完成"}
}

// A backup changes nothing it cannot undo: it can always roll back.
func (b *backupRun) pointOfNoReturn() int { return 4 }

// backupKinds are the objects a namespace backup keeps.
var backupKinds = []string{"configmaps", "secrets", "serviceaccounts", "roles", "rolebindings", "persistentvolumeclaims", "services",
	"deployments", "statefulsets", "daemonsets", "cronjobs", "horizontalpodautoscalers", "ingresses", "networkpolicies", "resourcequotas", "limitranges"}

func (b *backupRun) load(ctx context.Context, t *taskContext) (Backup, backupStore, string, error) {
	backup, err := t.service.Store.backup(ctx, b.params.BackupID)
	if err != nil {
		return Backup{}, nil, "", err
	}
	store, err := t.service.storeFor(ctx, backup)
	if err != nil {
		return backup, nil, "", err
	}
	passphrase, err := t.service.passphrase(backup)
	return backup, store, passphrase, err
}

// claimUsers maps claim -> the first pod (and its container and mount
// path) that mounts it.
func claimUsers(ctx context.Context, client *Client, as *Identity, namespace string) map[string][3]string {
	out := map[string][3]string{}
	var pods list
	if client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods", As: as}, &pods) != nil {
		return out
	}
	for _, pod := range pods.Items {
		if str(pod, "status", "phase") != "Running" {
			continue
		}
		volumes := map[string]string{}
		for _, entry := range anyList(dig(pod, "spec", "volumes")) {
			volume, _ := entry.(map[string]any)
			if claim := str(volume, "persistentVolumeClaim", "claimName"); claim != "" {
				volumes[str(volume, "name")] = claim
			}
		}
		for _, entry := range anyList(dig(pod, "spec", "containers")) {
			container, _ := entry.(map[string]any)
			for _, mount := range anyList(container["volumeMounts"]) {
				mountMap, _ := mount.(map[string]any)
				claim := volumes[str(mountMap, "name")]
				if claim == "" {
					continue
				}
				if _, seen := out[claim]; !seen {
					out[claim] = [3]string{str(pod, "metadata", "name"), str(container, "name"), str(mountMap, "mountPath")}
				}
			}
		}
	}
	return out
}

// volumeUsage measures a mounted volume with du in the pod using it
// (-1 when the image has no du or the exec fails).
func volumeUsage(ctx context.Context, t *taskContext, namespace, pod, container, mount string) int64 {
	if mount == "" || strings.ContainsAny(mount, "'\n") {
		return -1
	}
	measureCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var out bytes.Buffer
	if execStream(measureCtx, t.client, t.as, namespace, pod, container, []string{"du", "-sk", mount}, nil, &out) != nil {
		return -1
	}
	fields := strings.Fields(out.String())
	if len(fields) == 0 {
		return -1
	}
	kilobytes, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return -1
	}
	return kilobytes << 10
}

// databaseMethod tells how to export a volume used by a database image.
func databaseMethod(image, mount string) string {
	image = strings.ToLower(image)
	switch {
	case (strings.Contains(image, "mysql") || strings.Contains(image, "mariadb")) && (strings.Contains(mount, "mysql") || strings.Contains(mount, "mariadb")):
		return "mysql"
	case strings.Contains(image, "postgres") && strings.Contains(mount, "postgres"):
		return "postgres"
	case strings.Contains(image, "mongo") && (strings.Contains(mount, "/data/db") || strings.Contains(mount, "mongodb")):
		return "mongodb"
	case strings.Contains(image, "redis") && !strings.Contains(image, "exporter") && strings.Contains(mount, "data"):
		return "redis"
	}
	return ""
}

// Database exports and imports, run in the database's own container with
// its tools and the credentials from its environment.
const (
	mongoAuth = `if [ -n "$MONGO_INITDB_ROOT_USERNAME" ]; then set -- -u "$MONGO_INITDB_ROOT_USERNAME" -p "$MONGO_INITDB_ROOT_PASSWORD" --authenticationDatabase admin; elif [ -n "$MONGODB_ROOT_PASSWORD" ]; then set -- -u root -p "$MONGODB_ROOT_PASSWORD" --authenticationDatabase admin; fi; `
	redisAuth = `if [ -n "$REDIS_PASSWORD" ]; then export REDISCLI_AUTH="$REDIS_PASSWORD"; fi; `
	// Redis is exported as RESTORE commands (DUMP payloads with their TTL,
	// every database), so it imports into a running server whatever its
	// persistence settings.
	redisExport = redisAuth + `for n in $(redis-cli INFO keyspace | sed -n 's/^db\([0-9]*\):.*/\1/p'); do echo "SELECT $n"; redis-cli -n "$n" --scan | while IFS= read -r k; do t=$(redis-cli -n "$n" PTTL "$k"); [ "$t" -gt 0 ] 2>/dev/null || t=0; printf 'RESTORE %s %s %s REPLACE\n' "$(redis-cli --no-raw ECHO "$k")" "$t" "$(redis-cli -n "$n" --no-raw DUMP "$k")"; done; done`
)

func exportCommand(method, mount string) []string {
	switch method {
	case "mysql":
		return []string{"sh", "-c", `D=$(command -v mysqldump || command -v mariadb-dump); P="${MYSQL_ROOT_PASSWORD:-$MARIADB_ROOT_PASSWORD}"; exec "$D" --all-databases --single-transaction --routines --events --triggers -uroot -p"$P"`}
	case "postgres":
		return []string{"sh", "-c", `exec pg_dumpall -U "${POSTGRES_USER:-postgres}"`}
	case "mongodb":
		return []string{"sh", "-c", mongoAuth + `exec mongodump --archive --quiet "$@"`}
	case "redis":
		return []string{"sh", "-c", redisExport}
	}
	return []string{"sh", "-c", "cd " + shellQuote(mount) + " && tar cf - ."}
}

// importCommand reads size bytes of an export from stdin.
func importCommand(method string, size int64) []string {
	command := `head -c %d | mysql -uroot -p"${MYSQL_ROOT_PASSWORD:-$MARIADB_ROOT_PASSWORD}"`
	switch method {
	case "postgres":
		command = `head -c %d | psql -q -v ON_ERROR_STOP=0 -U "${POSTGRES_USER:-postgres}" -d postgres >/dev/null`
	case "mongodb":
		command = mongoAuth + `head -c %d | mongorestore --archive --drop --quiet "$@"`
	case "redis":
		command = redisAuth + `head -c %d | redis-cli >/dev/null`
	}
	return []string{"sh", "-c", fmt.Sprintf(command, size)}
}

var methodNames = map[string]string{"tar": "打包文件", "mysql": "MySQL 导出", "postgres": "PostgreSQL 导出", "mongodb": "MongoDB 导出", "redis": "Redis 导出"}

func (b *backupRun) run(ctx context.Context, t *taskContext, step int) error {
	backup, store, passphrase, err := b.load(ctx, t)
	if err != nil {
		return err
	}
	namespace := backup.Namespace
	save := func() error { return t.service.Store.saveBackup(context.Background(), backup) }
	switch step {
	case 0:
		var claims list
		if err := t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims", As: t.as}, &claims); err != nil {
			return translate(err)
		}
		users := claimUsers(ctx, t.client, t.as, namespace)
		var estimate int64
		allMeasured := true
		backup.Volumes = []VolumeBackup{}
		for _, claim := range claims.Items {
			name := str(claim, "metadata", "name")
			volume := VolumeBackup{Claim: name, Method: "tar", StorageClass: str(claim, "spec", "storageClassName"), Capacity: nonEmpty(str(claim, "status", "capacity", "storage"), str(claim, "spec", "resources", "requests", "storage"))}
			for _, mode := range anyList(dig(claim, "spec", "accessModes")) {
				volume.AccessModes = append(volume.AccessModes, fmt.Sprint(mode))
			}
			if user, ok := users[name]; ok {
				volume.Pod, volume.Container, volume.Mount = user[0], user[1], user[2]
				var pod map[string]any
				if t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods/" + user[0], As: t.as}, &pod) == nil {
					volume.Node = str(pod, "spec", "nodeName")
					for _, entry := range anyList(dig(pod, "spec", "containers")) {
						container, _ := entry.(map[string]any)
						if str(container, "name") == user[1] {
							if method := databaseMethod(str(container, "image"), user[2]); method != "" && !backup.Quiesce {
								volume.Method = method
							}
						}
					}
				}
			}
			// What the volume really holds, measured in the pod using it;
			// the claim's size when it cannot be measured.
			size, measured := int64(-1), false
			if volume.Pod != "" {
				size = volumeUsage(ctx, t, namespace, volume.Pod, volume.Container, volume.Mount)
			}
			if size >= 0 {
				measured = true
			} else {
				size = quantityBytes(volume.Capacity)
			}
			estimate += size
			allMeasured = allMeasured && measured
			backup.Volumes = append(backup.Volumes, volume)
		}
		if local, ok := store.(localStore); ok {
			free := freeBytes(filepath.Dir(filepath.Dir(local.dir)))
			if free >= 0 && free < backupReserve {
				return fmt.Errorf("备份目录只剩 %d MB，至少需要保留 %d MB / the backup folder has only %d MB free", free>>20, backupReserve>>20, free>>20)
			}
			if free >= 0 && estimate > free-backupReserve {
				if allMeasured {
					return fmt.Errorf("数据约 %d MB，备份目录剩余 %d MB（需保留 %d MB）：空间不够，请清理或改用对象存储 / not enough space for about %d MB", estimate>>20, free>>20, backupReserve>>20, estimate>>20)
				}
				t.logf("提醒：存储申请合计 %d MB，备份目录剩余 %d MB（实际占用通常更小；剩余不足 %d MB 时会自动停止）", estimate>>20, free>>20, backupReserve>>20)
			}
		}
		t.logf("%d 个存储申请：%s", len(backup.Volumes), describeVolumes(backup.Volumes))
		return save()
	case 1:
		var objects []map[string]any
		for _, name := range backupKinds {
			resource, _ := LookupResource(name)
			var items list
			if err := t.client.Do(ctx, Request{Path: resource.Path(namespace, ""), As: t.as}, &items); err != nil {
				if IsStatus(err, 404) {
					continue
				}
				return fmt.Errorf("%s: %w", resource.Kind, translate(err))
			}
			for _, item := range items.Items {
				if keepInBackup(resource.Kind, item) {
					item["apiVersion"], item["kind"] = resource.APIVersion(), resource.Kind
					objects = append(objects, cleanForBackup(item))
				}
			}
		}
		stored, _, err := t.service.writeFile(ctx, store, "objects.json.gz.enc", passphrase, func(w io.Writer) error {
			return json.NewEncoder(w).Encode(objects)
		})
		if err != nil {
			return err
		}
		backup.Objects, backup.Size = len(objects), stored
		t.logf("已导出 %d 个对象", len(objects))
		return save()
	case 2:
		if backup.Quiesce {
			if err := b.quiesce(ctx, t, namespace); err != nil {
				return err
			}
		}
		for index := range backup.Volumes {
			volume := &backup.Volumes[index]
			if backup.Snapshot && volume.Snapshot == "" {
				b.takeSnapshot(ctx, t, backup, volume)
				if err := save(); err != nil {
					return err
				}
			}
			if volume.File != "" && volume.Size > 0 {
				continue // done before an interruption
			}
			volume.File = fmt.Sprintf("volume-%d-%s.gz.enc", index, volume.Claim)
			if volume.Method != "tar" {
				volume.File = fmt.Sprintf("volume-%d-%s.sql.gz.enc", index, volume.Claim)
			}
			pod, container, mount := volume.Pod, volume.Container, volume.Mount
			var helper string
			if pod == "" || backup.Quiesce {
				helper, err = startHelper(ctx, t, namespace, volume.Claim, true, "")
				if err != nil {
					return err
				}
				pod, container, mount = helper, "helper", "/data"
			} else if volume.Method == "tar" && !hasTar(ctx, t, namespace, pod, container) {
				// The app's image has no tar: read the volume from a helper
				// on the app's node, where a single-node volume can be
				// mounted a second time (not a ReadWriteOncePod one).
				if contains(volume.AccessModes, "ReadWriteOncePod") {
					return fmt.Errorf("存储 %s 只允许一个 Pod 挂载，而 %s 的镜像里没有 tar：请勾选“备份时暂停负载”后重试 / the image has no tar and the volume allows one pod only: back up with the workload paused", volume.Claim, pod)
				}
				t.logf("%s 的镜像里没有 tar，改用同一节点（%s）上的辅助 Pod 读取", pod, nonEmpty(volume.Node, "?"))
				helper, err = startHelper(ctx, t, namespace, volume.Claim, true, volume.Node)
				if err != nil {
					return err
				}
				pod, container, mount = helper, "helper", "/data"
			}
			command := exportCommand(volume.Method, mount)
			t.logf("备份 %s（%s）", volume.Claim, methodNames[volume.Method])
			stored, raw, err := t.service.writeFile(ctx, store, volume.File, passphrase, func(w io.Writer) error {
				return execStream(ctx, t.client, t.as, namespace, pod, container, command, nil, w)
			})
			if helper != "" {
				deleteHelper(t, namespace, helper)
			}
			if err != nil {
				if volume.Method != "tar" {
					return fmt.Errorf("数据库导出失败（可以改用“备份时暂停负载”按文件备份）：%w", err)
				}
				return err
			}
			volume.Size, volume.Raw = stored, raw
			backup.Size += stored
			t.logf("%s：%d MB（压缩前 %d MB）", volume.Claim, stored>>20, raw>>20)
			if err := save(); err != nil {
				return err
			}
		}
		return b.resume(ctx, t, namespace)
	default:
		now := t.service.now()
		backup.State, backup.FinishedAt = "done", &now
		if err := save(); err != nil {
			return err
		}
		t.service.audit(ctx, t.user, "k8s.backup", t.cluster, "success", fmt.Sprintf("%s: %d objects, %d volumes, %d MB", namespace, backup.Objects, len(backup.Volumes), backup.Size>>20))
		if backup.ScheduleID != "" {
			t.service.applyRetention(ctx, backup.ScheduleID)
		}
		return nil
	}
}

func describeVolumes(volumes []VolumeBackup) string {
	var parts []string
	for _, volume := range volumes {
		parts = append(parts, volume.Claim+"("+volume.Method+")")
	}
	if len(parts) == 0 {
		return "无"
	}
	return strings.Join(parts, ", ")
}

// keepInBackup skips what the cluster recreates by itself.
func keepInBackup(kind string, object map[string]any) bool {
	name := str(object, "metadata", "name")
	if len(anyList(dig(object, "metadata", "ownerReferences"))) > 0 {
		return false
	}
	switch kind {
	case "ConfigMap":
		return name != "kube-root-ca.crt"
	case "ServiceAccount":
		return name != "default"
	case "Secret":
		return str(object, "type") != "kubernetes.io/service-account-token"
	}
	return true
}

// cleanForBackup drops what the cluster assigns.
func cleanForBackup(object map[string]any) map[string]any {
	delete(object, "status")
	metadata, _ := object["metadata"].(map[string]any)
	for _, key := range []string{"uid", "resourceVersion", "generation", "creationTimestamp", "managedFields", "selfLink", "deletionTimestamp", "deletionGracePeriodSeconds"} {
		delete(metadata, key)
	}
	if annotations, ok := metadata["annotations"].(map[string]any); ok {
		delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
		for key := range annotations {
			if strings.HasPrefix(key, "pv.kubernetes.io/") || strings.HasPrefix(key, "volume.beta.kubernetes.io/") || strings.HasPrefix(key, "volume.kubernetes.io/") {
				delete(annotations, key)
			}
		}
	}
	if str(object, "kind") == "Service" {
		spec, _ := object["spec"].(map[string]any)
		delete(spec, "clusterIP")
		delete(spec, "clusterIPs")
	}
	if str(object, "kind") == "PersistentVolumeClaim" {
		spec, _ := object["spec"].(map[string]any)
		delete(spec, "volumeName")
	}
	return object
}

// quiesce scales the namespace's Deployments and StatefulSets to zero and
// remembers their replicas.
func (b *backupRun) quiesce(ctx context.Context, t *taskContext, namespace string) error {
	saved := map[string]int{}
	if data := t.task.Data["quiesced"]; data != "" {
		if err := json.Unmarshal([]byte(data), &saved); err != nil {
			return fmt.Errorf("invalid workload recovery journal: %w", err)
		}
	} else {
		for _, name := range []string{"deployments", "statefulsets"} {
			resource, _ := LookupResource(name)
			var items list
			if err := t.client.Do(ctx, Request{Path: resource.Path(namespace, ""), As: t.as}, &items); err != nil {
				return translate(err)
			}
			for _, item := range items.Items {
				replicas := intOf(dig(item, "spec", "replicas"), 1)
				if replicas == 0 {
					continue
				}
				key := name + "/" + str(item, "metadata", "name")
				saved[key] = replicas
			}
		}
		data, _ := json.Marshal(saved)
		if t.task.Data == nil {
			t.task.Data = map[string]string{}
		}
		t.task.Data["quiesced"] = string(data)
		t.task.Data["quiescedNamespace"] = namespace
		// Save every original replica count before the first external write.
		if t.service == nil || t.service.Store.DB == nil {
			delete(t.task.Data, "quiesced")
			delete(t.task.Data, "quiescedNamespace")
			return errors.New("workload recovery journal storage unavailable")
		}
		if err := t.service.Store.saveTask(ctx, *t.task); err != nil {
			delete(t.task.Data, "quiesced")
			delete(t.task.Data, "quiescedNamespace")
			return fmt.Errorf("save workload recovery journal: %w", err)
		}
	}
	keys := make([]string, 0, len(saved))
	for key := range saved {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		kind, name, _ := strings.Cut(key, "/")
		resource, ok := LookupResource(kind)
		if !ok || name == "" {
			return errors.New("invalid workload recovery journal entry")
		}
		if err := scaleTo(ctx, t, resource, namespace, name, 0); err != nil {
			return err
		}
	}
	t.logf("已暂停 %d 个负载", len(saved))
	return waitFor(ctx, 5*time.Minute, func() (bool, error) {
		var pods list
		if t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods", As: t.as}, &pods) != nil {
			return false, nil
		}
		for _, pod := range pods.Items {
			if len(anyList(dig(pod, "metadata", "ownerReferences"))) > 0 && str(pod, "metadata", "labels", "server-panel.io/helper") == "" {
				return false, nil
			}
		}
		return true, nil
	}, "the workloads did not stop in 5 minutes")
}

func (b *backupRun) resume(ctx context.Context, t *taskContext, namespace string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	var saved map[string]int
	journal := t.task.Data["quiesced"]
	if journal == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(journal), &saved); err != nil {
		return fmt.Errorf("invalid workload recovery journal: %w", err)
	}
	if len(saved) == 0 {
		return nil
	}
	var failed error
	for key, replicas := range saved {
		kind, name, _ := strings.Cut(key, "/")
		resource, _ := LookupResource(kind)
		if err := scaleTo(ctx, t, resource, namespace, name, replicas); err != nil {
			failed = err
		}
	}
	if failed == nil {
		delete(t.task.Data, "quiesced")
		if err := t.service.Store.saveTask(ctx, *t.task); err != nil {
			t.task.Data["quiesced"] = journal
			return fmt.Errorf("save workload recovery completion: %w", err)
		}
		t.logf("已恢复 %d 个负载的副本数", len(saved))
	}
	return failed
}

func scaleTo(ctx context.Context, t *taskContext, resource Resource, namespace, name string, replicas int) error {
	body, _ := json.Marshal(map[string]any{"spec": map[string]any{"replicas": replicas}})
	return translate(t.client.Do(ctx, Request{Method: "PATCH", Path: resource.Path(namespace, name) + "/scale", Body: body, ContentType: "application/merge-patch+json", As: t.as}, nil))
}

func (b *backupRun) rollback(ctx context.Context, t *taskContext) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	namespace := t.task.Data["quiescedNamespace"]
	var resumeErr error
	if namespace != "" {
		resumeErr = b.resume(ctx, t, namespace)
	}
	backup, err := t.service.Store.backup(ctx, b.params.BackupID)
	if err != nil {
		return errors.Join(err, resumeErr)
	}
	if namespace == "" {
		resumeErr = b.resume(ctx, t, backup.Namespace)
	}
	if resumeErr != nil {
		return resumeErr
	}
	if store, err := t.service.storeFor(ctx, backup); err == nil {
		_ = store.remove(ctx, backupFiles(backup))
	}
	backup.State = "failed"
	backup.Error = t.task.Error
	if backup.Error == "" && len(t.task.Log) > 0 {
		backup.Error = t.task.Log[len(t.task.Log)-1]
	}
	_ = t.service.Store.saveBackup(context.Background(), backup)
	return resumeErr
}

// hasTar reports whether a container can run tar.
func hasTar(ctx context.Context, t *taskContext, namespace, pod, container string) bool {
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return execStream(checkCtx, t.client, t.as, namespace, pod, container, []string{"sh", "-c", "command -v tar"}, nil, io.Discard) == nil
}

// startHelper runs a small pod that mounts a claim (read-only for backups)
// and waits until it runs. Volumes bound to a node schedule it there; node
// pins it next to the pod already using a single-node volume.
func startHelper(ctx context.Context, t *taskContext, namespace, claim string, readOnly bool, node string) (string, error) {
	name := trimName("sp-volume-"+claim, 50) + "-" + strconv.FormatInt(time.Now().Unix()%100000, 10)
	container := helperContainer("helper", []any{"sleep", "21600"})
	container["volumeMounts"] = []any{map[string]any{"name": "data", "mountPath": "/data", "readOnly": readOnly}}
	spec := map[string]any{
		"restartPolicy": "Never",
		"containers":    []any{container},
		"volumes":       []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": claim, "readOnly": readOnly}}},
	}
	if node != "" {
		spec["nodeName"] = node
	}
	pod := map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": name, "namespace": namespace, "labels": map[string]any{"server-panel.io/helper": "volume"}},
		"spec":     spec,
	}
	if _, err := applyObject(ctx, t.client, t.as, pod, false, true); err != nil {
		return "", translate(err)
	}
	err := waitFor(ctx, 5*time.Minute, func() (bool, error) {
		var current map[string]any
		if err := t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods/" + name, As: t.as}, &current); err != nil {
			return false, nil
		}
		switch str(current, "status", "phase") {
		case "Running":
			return true, nil
		case "Failed", "Succeeded":
			return false, fmt.Errorf("the helper pod for %s stopped", claim)
		}
		return false, nil
	}, "辅助 Pod 没有在 5 分钟内启动（存储可能正被其他节点上的 Pod 独占挂载）：请勾选“备份时暂停负载”后重试 / the helper pod for "+claim+" did not start (the volume may be attached to another node); back up with the workload paused")
	if err != nil {
		deleteHelper(t, namespace, name)
	}
	return name, err
}

func deleteHelper(t *taskContext, namespace, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = t.client.Do(ctx, Request{Method: "DELETE", Path: "/api/v1/namespaces/" + namespace + "/pods/" + name, Query: url.Values{"gracePeriodSeconds": {"0"}}, As: t.as}, nil)
}

// ---- restore ----

// RestoreParams restores a backup into a cluster and namespace, mapping
// storage classes ("" = the target cluster's default).
type RestoreParams struct {
	BackupID   string            `json:"backupId"`
	Namespace  string            `json:"namespace"`
	StorageMap map[string]string `json:"storageMap,omitempty"`
}

// StartRestore restores a backup as a task (administrators).
func (s *Service) StartRestore(ctx context.Context, user hosts.User, clusterID string, params RestoreParams) (Task, error) {
	if user.Role != RoleAdmin {
		return Task{}, ErrDenied
	}
	backup, err := s.Store.backup(ctx, params.BackupID)
	if err != nil {
		return Task{}, err
	}
	if backup.State != "done" {
		return Task{}, fmt.Errorf("%w: only finished backups can be restored", ErrInvalid)
	}
	params.Namespace = nonEmpty(params.Namespace, backup.Namespace)
	if !segment.MatchString(params.Namespace) || SystemNamespaces[params.Namespace] {
		return Task{}, ErrInvalid
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	return s.startTask(ctx, user, cluster, "restore", "恢复 "+backup.Namespace+" → "+params.Namespace, params, true, namespaceLock(params.Namespace))
}

type restoreRun struct{ params RestoreParams }

func (r *restoreRun) steps() []string {
	return []string{"读取备份", "准备命名空间和存储", "恢复文件数据", "恢复对象", "导入数据库", "检查负载"}
}

// Objects written in step 3 are the point of no return.
func (r *restoreRun) pointOfNoReturn() int { return 3 }

func (r *restoreRun) load(ctx context.Context, t *taskContext) (Backup, backupStore, string, []map[string]any, error) {
	backup, err := t.service.Store.backup(ctx, r.params.BackupID)
	if err != nil {
		return Backup{}, nil, "", nil, err
	}
	store, err := t.service.storeFor(ctx, backup)
	if err != nil {
		return backup, nil, "", nil, err
	}
	passphrase, err := t.service.passphrase(backup)
	if err != nil {
		return backup, nil, "", nil, err
	}
	file, _, err := t.service.readFile(ctx, store, "objects.json.gz.enc", passphrase)
	if err != nil {
		return backup, nil, "", nil, err
	}
	defer file.Close()
	var objects []map[string]any
	if err := json.NewDecoder(file).Decode(&objects); err != nil {
		return backup, nil, "", nil, fmt.Errorf("the backup's object list is damaged: %w", err)
	}
	// Into the target namespace.
	for _, object := range objects {
		metadata, _ := object["metadata"].(map[string]any)
		metadata["namespace"] = r.params.Namespace
		if str(object, "kind") == "RoleBinding" {
			for _, entry := range anyList(object["subjects"]) {
				subject, _ := entry.(map[string]any)
				if subject["namespace"] == backup.Namespace {
					subject["namespace"] = r.params.Namespace
				}
			}
		}
	}
	return backup, store, passphrase, objects, nil
}

func (r *restoreRun) run(ctx context.Context, t *taskContext, step int) error {
	backup, store, passphrase, objects, err := r.load(ctx, t)
	if err != nil {
		return err
	}
	namespace := r.params.Namespace
	switch step {
	case 0:
		t.logf("备份：%s/%s，%d 个对象，%d 个存储申请", backup.ClusterName, backup.Namespace, backup.Objects, len(backup.Volumes))
		return nil
	case 1:
		ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": namespace}}
		if current, _ := t.service.current(ctx, t.client, ns); current == nil {
			if _, err := applyObject(ctx, t.client, t.as, ns, false, true); err != nil {
				return translate(err)
			}
			t.task.Data["createdNamespace"] = "1"
		}
		classes := map[string]bool{}
		var list list
		if t.client.Do(ctx, Request{Path: "/apis/storage.k8s.io/v1/storageclasses", As: t.as}, &list) == nil {
			for _, item := range list.Items {
				classes[str(item, "metadata", "name")] = true
			}
		}
		var created []string
		for _, object := range objects {
			if str(object, "kind") != "PersistentVolumeClaim" {
				continue
			}
			spec, _ := object["spec"].(map[string]any)
			class, _ := spec["storageClassName"].(string)
			if mapped, ok := r.params.StorageMap[class]; ok {
				class = mapped
			}
			if class == "" || !classes[class] {
				delete(spec, "storageClassName") // the target cluster's default
			} else {
				spec["storageClassName"] = class
			}
			delete(spec, "dataSource")
			delete(spec, "dataSourceRef")
			if source := r.snapshotSource(ctx, t, backup, str(object, "metadata", "name")); source != nil {
				spec["dataSource"] = source
				t.task.Data["snap-"+str(object, "metadata", "name")] = "1"
				t.logf("存储申请 %s 从快照 %s 恢复", str(object, "metadata", "name"), source["name"])
			}
			if current, _ := t.service.current(ctx, t.client, object); current != nil {
				t.logf("存储申请 %s 已存在，沿用", str(object, "metadata", "name"))
				continue
			}
			if _, err := applyObject(ctx, t.client, t.as, object, false, true); err != nil {
				return fmt.Errorf("claim %s: %w", str(object, "metadata", "name"), translate(err))
			}
			created = append(created, str(object, "metadata", "name"))
		}
		t.task.Data["createdClaims"] = strings.Join(created, ",")
		t.logf("已创建 %d 个存储申请", len(created))
		return nil
	case 2:
		for index, volume := range backup.Volumes {
			if volume.Method != "tar" || volume.File == "" || t.task.Data["files-"+strconv.Itoa(index)] != "" || t.task.Data["snap-"+volume.Claim] != "" {
				continue
			}
			if err := r.feed(ctx, t, store, passphrase, volume, namespace, "", "", nil); err != nil {
				return err
			}
			t.task.Data["files-"+strconv.Itoa(index)] = "1"
		}
		return nil
	case 3:
		var applied int
		for _, object := range objects {
			kind := str(object, "kind")
			if kind == "PersistentVolumeClaim" || kind == "Namespace" {
				continue
			}
			if _, err := applyObject(ctx, t.client, t.as, object, false, true); err != nil {
				return fmt.Errorf("%s %s: %w", kind, str(object, "metadata", "name"), translate(err))
			}
			applied++
		}
		t.logf("已恢复 %d 个对象", applied)
		t.service.audit(ctx, t.user, "k8s.restore", t.cluster, "success", fmt.Sprintf("%s/%s -> %s: %d objects", backup.ClusterName, backup.Namespace, namespace, applied))
		return nil
	case 4:
		for index, volume := range backup.Volumes {
			if volume.Method == "tar" || t.task.Data["db-"+strconv.Itoa(index)] != "" || t.task.Data["snap-"+volume.Claim] != "" {
				continue
			}
			pod, container := "", ""
			err := waitFor(ctx, 10*time.Minute, func() (bool, error) {
				users := claimUsers(ctx, t.client, t.as, namespace)
				user, ok := users[volume.Claim]
				if !ok {
					return false, nil
				}
				var current map[string]any
				if t.client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/pods/" + user[0], As: t.as}, &current) != nil {
					return false, nil
				}
				for _, entry := range anyList(dig(current, "status", "containerStatuses")) {
					status, _ := entry.(map[string]any)
					if str(status, "name") == user[1] && status["ready"] == true {
						pod, container = user[0], user[1]
						return true, nil
					}
				}
				return false, nil
			}, "the database using "+volume.Claim+" did not become ready")
			if err != nil {
				return err
			}
			method := volume.Method
			if err := r.feed(ctx, t, store, passphrase, volume, namespace, pod, container, func(size int64) []string {
				return importCommand(method, size)
			}); err != nil {
				return err
			}
			t.task.Data["db-"+strconv.Itoa(index)] = "1"
		}
		return nil
	default:
		err := waitFor(ctx, restoreSettle, func() (bool, error) {
			for _, name := range []string{"deployments", "statefulsets"} {
				resource, _ := LookupResource(name)
				var items list
				if t.client.Do(ctx, Request{Path: resource.Path(namespace, ""), As: t.as}, &items) != nil {
					return false, nil
				}
				for _, item := range items.Items {
					if intOf(dig(item, "status", "readyReplicas"), 0) < intOf(dig(item, "spec", "replicas"), 1) {
						return false, nil
					}
				}
			}
			return true, nil
		}, "")
		if err != nil {
			t.logf("提醒：部分负载在 5 分钟内还没就绪，请在负载页查看")
		} else {
			t.logf("所有负载已就绪")
		}
		return nil
	}
}

// feed sends a stored volume file into a pod: a helper pod that unpacks a
// tar into the claim, or the database's own pod with command.
func (r *restoreRun) feed(ctx context.Context, t *taskContext, store backupStore, passphrase string, volume VolumeBackup, namespace, pod, container string, command func(int64) []string) error {
	file, size, err := t.service.readFile(ctx, store, volume.File, passphrase)
	if err != nil {
		return err
	}
	defer file.Close()
	if command == nil {
		helper, err := startHelper(ctx, t, namespace, volume.Claim, false, "")
		if err != nil {
			return err
		}
		defer deleteHelper(t, namespace, helper)
		pod, container = helper, "helper"
		command = func(size int64) []string {
			return []string{"sh", "-c", fmt.Sprintf("head -c %d | tar xf - -C /data", size)}
		}
	}
	t.logf("恢复 %s（%d MB）", volume.Claim, size>>20)
	return execStream(ctx, t.client, t.as, namespace, pod, container, command(size), file, io.Discard)
}

func (r *restoreRun) rollback(ctx context.Context, t *taskContext) error {
	namespace := r.params.Namespace
	for _, claim := range strings.Split(t.task.Data["createdClaims"], ",") {
		if claim != "" {
			_ = t.client.Do(ctx, Request{Method: "DELETE", Path: "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims/" + claim, As: t.as}, nil)
		}
	}
	if t.task.Data["createdNamespace"] == "1" {
		_ = t.client.Do(ctx, Request{Method: "DELETE", Path: "/api/v1/namespaces/" + namespace, As: t.as}, nil)
	}
	return nil
}

// ---- schedules ----

var timeOfDay = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// SaveSchedule adds or changes a backup schedule.
func (s *Service) SaveSchedule(ctx context.Context, user hosts.User, clusterID string, input BackupSchedule) (BackupSchedule, error) {
	if user.Role != RoleAdmin {
		return BackupSchedule{}, ErrDenied
	}
	if _, err := s.Cluster(ctx, user, clusterID); err != nil {
		return BackupSchedule{}, err
	}
	if !segment.MatchString(input.Namespace) || input.EveryHours < 1 || input.EveryHours > 24*30 || input.Keep < 1 || input.Keep > 365 || (input.At != "" && !timeOfDay.MatchString(input.At)) {
		return BackupSchedule{}, ErrInvalid
	}
	input.Target = nonEmpty(input.Target, "local")
	if input.Target != "local" {
		if _, err := s.target(ctx, input.Target); err != nil {
			return BackupSchedule{}, err
		}
	}
	schedules, err := s.Store.schedules(ctx)
	if err != nil {
		return BackupSchedule{}, err
	}
	if input.ID == "" {
		input.ID = uuid.NewString()
	} else {
		found := false
		for _, schedule := range schedules {
			if schedule.ID == input.ID {
				found, input.LastRun = true, schedule.LastRun
			}
		}
		if !found {
			return BackupSchedule{}, ErrNotFound
		}
	}
	input.ClusterID, input.CreatedBy, input.UpdatedAt = clusterID, user.ID, s.now()
	if err := s.Store.saveSchedule(ctx, input); err != nil {
		return BackupSchedule{}, err
	}
	return input, nil
}

// DeleteSchedule removes a schedule (its backups stay).
func (s *Service) DeleteSchedule(ctx context.Context, user hosts.User, id string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	return s.Store.saveJSON(ctx, `DELETE FROM k8s_backup_schedules WHERE id=?`, id)
}

// Schedules lists the schedules (administrators).
func (s *Service) Schedules(ctx context.Context, user hosts.User) ([]BackupSchedule, error) {
	if user.Role != RoleAdmin {
		return nil, ErrDenied
	}
	schedules, err := s.Store.schedules(ctx)
	now := s.now()
	for index := range schedules {
		if next, ok := schedules[index].next(now); ok {
			schedules[index].NextRun = &next
		}
	}
	return schedules, err
}

// next is the first time from now on that due will report.
func (schedule BackupSchedule) next(now time.Time) (time.Time, bool) {
	if !schedule.Enabled || schedule.EveryHours < 1 {
		return time.Time{}, false
	}
	every := time.Duration(schedule.EveryHours) * time.Hour
	if schedule.At != "" && schedule.EveryHours >= 24 && len(schedule.At) == 5 {
		hour, _ := strconv.Atoi(schedule.At[:2])
		minute, _ := strconv.Atoi(schedule.At[3:])
		local := now.Local()
		slot := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, time.Local)
		for slot.Before(now) && !schedule.due(now) || !schedule.LastRun.IsZero() && slot.Sub(schedule.LastRun) < every-time.Hour {
			slot = slot.Add(24 * time.Hour)
		}
		if schedule.due(now) {
			return now, true
		}
		return slot, true
	}
	if schedule.LastRun.IsZero() || schedule.due(now) {
		return now, true
	}
	return schedule.LastRun.Add(every), true
}

// due reports whether a schedule should run now.
func (schedule BackupSchedule) due(now time.Time) bool {
	if !schedule.Enabled {
		return false
	}
	every := time.Duration(schedule.EveryHours) * time.Hour
	if schedule.At != "" && schedule.EveryHours >= 24 {
		hour, _ := strconv.Atoi(schedule.At[:2])
		minute, _ := strconv.Atoi(schedule.At[3:])
		local := now.Local()
		slot := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, time.Local)
		if local.Before(slot) {
			return false
		}
		return schedule.LastRun.IsZero() || now.Sub(schedule.LastRun) >= every-time.Hour
	}
	return schedule.LastRun.IsZero() || now.Sub(schedule.LastRun) >= every
}

// RunBackups starts due scheduled backups every interval.
func (s *Service) RunBackups(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		schedules, err := s.Store.schedules(ctx)
		if err != nil {
			continue
		}
		now := s.now()
		for _, schedule := range schedules {
			if !schedule.due(now) {
				continue
			}
			schedule.LastRun = now
			_ = s.Store.saveSchedule(ctx, schedule)
			user := hosts.User{ID: schedule.CreatedBy, Role: RoleAdmin}
			if s.UserRole != nil && s.UserRole(ctx, schedule.CreatedBy) != RoleAdmin {
				// The administrator who set it up is gone or no longer one.
				if s.Notify != nil {
					s.Notify("warning", "K8s 定时备份没有开始 / Scheduled K8s backup did not start", schedule.Namespace+": 创建这个计划的管理员已不可用，请重新保存计划 / the administrator who created this schedule is no longer available; save the schedule again", false)
				}
				continue
			}
			if _, _, err := s.StartBackup(ctx, user, schedule.ClusterID, BackupInput{Namespace: schedule.Namespace, Target: schedule.Target, Quiesce: schedule.Quiesce, Snapshot: schedule.Snapshot, schedule: schedule.ID}); err != nil && s.Notify != nil {
				s.Notify("warning", "K8s 定时备份没有开始 / Scheduled K8s backup did not start", schedule.Namespace+": "+err.Error(), false)
			}
		}
	}
}

// applyRetention deletes a schedule's oldest finished backups beyond Keep.
func (s *Service) applyRetention(ctx context.Context, scheduleID string) {
	schedules, _ := s.Store.schedules(ctx)
	keep := 0
	for _, schedule := range schedules {
		if schedule.ID == scheduleID {
			keep = schedule.Keep
		}
	}
	if keep < 1 {
		return
	}
	backups, _ := s.Store.backups(ctx)
	count := 0
	for _, backup := range backups { // newest first
		if backup.ScheduleID != scheduleID || backup.State != "done" {
			continue
		}
		count++
		if count > keep {
			_ = s.removeBackup(ctx, backup)
		}
	}
}

// restoreSettle is how long a restore waits for the workloads to be ready.
var restoreSettle = 5 * time.Minute
