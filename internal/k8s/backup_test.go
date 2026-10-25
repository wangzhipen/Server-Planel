package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// fakeS3 keeps multipart uploads in memory and checks every request is signed.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	parts   map[string]map[string][]byte
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") || r.Header.Get("x-amz-content-sha256") != "UNSIGNED-PAYLOAD" {
		http.Error(w, "<Error><Code>AccessDenied</Code></Error>", 403)
		return
	}
	key := r.URL.Path
	query := r.URL.Query()
	switch {
	case r.Method == http.MethodPost && query.Has("uploads"):
		f.parts[key] = map[string][]byte{}
		_, _ = w.Write([]byte("<InitiateMultipartUploadResult><UploadId>u1</UploadId></InitiateMultipartUploadResult>"))
	case r.Method == http.MethodPut && query.Get("uploadId") == "u1":
		data, _ := io.ReadAll(r.Body)
		f.parts[key][query.Get("partNumber")] = data
		w.Header().Set("ETag", `"etag-`+query.Get("partNumber")+`"`)
	case r.Method == http.MethodPost && query.Get("uploadId") == "u1":
		body, _ := io.ReadAll(r.Body)
		var joined []byte
		for index := 1; index <= len(f.parts[key]); index++ {
			number := string(rune('0' + index))
			if !bytes.Contains(body, []byte("<PartNumber>"+number+"</PartNumber>")) {
				http.Error(w, "missing part", 400)
				return
			}
			joined = append(joined, f.parts[key][number]...)
		}
		f.objects[key] = joined
		_, _ = w.Write([]byte("<CompleteMultipartUploadResult/>"))
	case r.Method == http.MethodGet:
		data, ok := f.objects[key]
		if !ok {
			http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", 404)
			return
		}
		_, _ = w.Write(data)
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		http.Error(w, "unexpected", 400)
	}
}

func TestS3MultipartRoundTrip(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{}, parts: map[string]map[string][]byte{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	target := s3Target{Endpoint: server.URL, Bucket: "backups", Prefix: "panel", AccessKey: "AK", SecretKey: "SK", PathStyle: true}
	if err := target.check(context.Background()); err != nil {
		t.Fatal(err)
	}
	writer, err := target.create(context.Background(), "a/b.bin")
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("0123456789abcdef"), (s3PartSize/16)+1000) // two parts
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if len(fake.parts["/backups/panel/a/b.bin"]) != 2 {
		t.Fatalf("parts=%d", len(fake.parts["/backups/panel/a/b.bin"]))
	}
	reader, err := target.open(context.Background(), "a/b.bin")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(reader)
	reader.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("read %d bytes, want %d", len(got), len(payload))
	}
	if err := target.remove(context.Background(), "a/b.bin"); err != nil {
		t.Fatal(err)
	}
	bad := target
	bad.AccessKey = "other"
	if bad.check(context.Background()) == nil {
		t.Fatal("a rejected signature must fail the check")
	}
	if url, _ := (s3Target{Endpoint: "https://oss.example.com", Bucket: "b"}).objectURL("k8s/x y", nil); url.Host != "b.oss.example.com" || url.EscapedPath() != "/k8s/x%20y" {
		t.Fatalf("virtual-hosted url=%v", url)
	}
}

func TestEncryptedFileRoundTrip(t *testing.T) {
	service := &Service{}
	store := localStore{dir: filepath.Join(t.TempDir(), "b1")}
	data := strings.Repeat("backup data ", 10000)
	stored, raw, err := service.writeFile(context.Background(), store, "f.gz.enc", "passphrase-1", func(w io.Writer) error {
		_, err := io.WriteString(w, data)
		return err
	})
	if err != nil || raw != int64(len(data)) || stored <= 0 || stored >= raw {
		t.Fatalf("stored=%d raw=%d err=%v", stored, raw, err)
	}
	onDisk, _ := os.ReadFile(filepath.Join(store.dir, "f.gz.enc"))
	if bytes.Contains(onDisk, []byte("backup data")) {
		t.Fatal("the file must be encrypted")
	}
	file, size, err := service.readFile(context.Background(), store, "f.gz.enc", "passphrase-1")
	if err != nil || size != int64(len(data)) {
		t.Fatalf("size=%d err=%v", size, err)
	}
	back, _ := io.ReadAll(file)
	file.Close()
	if string(back) != data {
		t.Fatal("content changed")
	}
	if _, _, err := service.readFile(context.Background(), store, "f.gz.enc", "wrong-passphrase"); err == nil {
		t.Fatal("a wrong key must fail")
	}
	// A producer error is reported.
	if _, _, err := service.writeFile(context.Background(), store, "g", "passphrase-1", func(io.Writer) error { return io.ErrClosedPipe }); err == nil {
		t.Fatal("producer errors must surface")
	}
}

func TestScheduleDue(t *testing.T) {
	now := time.Date(2026, 10, 21, 4, 0, 0, 0, time.Local)
	daily := BackupSchedule{Enabled: true, EveryHours: 24, At: "03:00"}
	if !daily.due(now) {
		t.Fatal("a never-run daily schedule past its time is due")
	}
	daily.LastRun = now.Add(-time.Hour)
	if daily.due(now) {
		t.Fatal("ran an hour ago")
	}
	early := BackupSchedule{Enabled: true, EveryHours: 24, At: "05:00"}
	if early.due(now) {
		t.Fatal("before its time of day")
	}
	hourly := BackupSchedule{Enabled: true, EveryHours: 6, LastRun: now.Add(-7 * time.Hour)}
	if !hourly.due(now) || (BackupSchedule{EveryHours: 6}).due(now) {
		t.Fatal("interval and disabled schedules")
	}
}

func TestBackupObjectsCleaned(t *testing.T) {
	if keepInBackup("ConfigMap", map[string]any{"metadata": map[string]any{"name": "kube-root-ca.crt"}}) ||
		keepInBackup("Secret", map[string]any{"type": "kubernetes.io/service-account-token", "metadata": map[string]any{"name": "x"}}) ||
		keepInBackup("Deployment", map[string]any{"metadata": map[string]any{"name": "x", "ownerReferences": []any{map[string]any{}}}}) {
		t.Fatal("generated objects must be skipped")
	}
	service := cleanForBackup(map[string]any{"kind": "Service", "metadata": map[string]any{"name": "web", "uid": "u", "resourceVersion": "1"}, "spec": map[string]any{"clusterIP": "10.0.0.1", "ports": []any{}}, "status": map[string]any{}})
	if service["status"] != nil || dig(service, "metadata", "uid") != nil || dig(service, "spec", "clusterIP") != nil {
		t.Fatalf("cleaned=%v", service)
	}
	if databaseMethod("docker.m.daocloud.io/library/mysql:8.4", "/var/lib/mysql") != "mysql" || databaseMethod("postgres:16", "/var/lib/postgresql/data") != "postgres" || databaseMethod("nginx", "/data") != "" ||
		databaseMethod("mongo:7", "/data/db") != "mongodb" || databaseMethod("bitnami/redis:7.2", "/bitnami/redis/data") != "redis" || databaseMethod("oliver006/redis_exporter", "/data") != "" {
		t.Fatal("database detection")
	}
}

func TestBackupAndRestoreObjects(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	service.BackupRoot = t.TempDir()
	restoreSettle = 50 * time.Millisecond
	defer func() { restoreSettle = 5 * time.Minute }()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	ctx := context.Background()
	seed := func(path string, object map[string]any) { api.memory.objects[path] = object }
	seed("/api/v1/namespaces/shop/configmaps/settings", map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "settings", "namespace": "shop", "uid": "x"}, "data": map[string]any{"mode": "prod"}})
	seed("/api/v1/namespaces/shop/secrets/db", map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "db", "namespace": "shop"}, "data": map[string]any{"password": "czNjcmV0"}})
	seed("/apis/apps/v1/namespaces/shop/deployments/web", map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "web", "namespace": "shop"}, "spec": map[string]any{"replicas": 1}, "status": map[string]any{"readyReplicas": 1}})

	if _, _, err := service.StartBackup(ctx, hosts.User{ID: "u-op", Role: "operator"}, "c1", BackupInput{Namespace: "shop"}); err == nil {
		t.Fatal("only administrators may back up (the backup holds Secrets)")
	}
	backup, task, err := service.StartBackup(ctx, admin, "c1", BackupInput{Namespace: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("backup task=%+v", done)
	}
	backups, _ := service.Backups(ctx, admin)
	if len(backups) != 1 || backups[0].State != "done" || backups[0].Objects != 3 || backups[0].Key != "" {
		t.Fatalf("backups=%+v", backups)
	}
	files, _ := os.ReadDir(filepath.Join(service.BackupRoot, "c1", backup.ID))
	if len(files) != 1 {
		t.Fatalf("files=%v", files)
	}
	raw, _ := os.ReadFile(filepath.Join(service.BackupRoot, "c1", backup.ID, files[0].Name()))
	if bytes.Contains(raw, []byte("czNjcmV0")) || bytes.Contains(raw, []byte("settings")) {
		t.Fatal("the backup file must be encrypted")
	}

	// Restore into another namespace.
	restore, err := service.StartRestore(ctx, admin, "c1", RestoreParams{BackupID: backup.ID, Namespace: "shop-copy"})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitState(t, service, restore.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("restore task=%+v", done)
	}
	if api.memory.get("/api/v1/namespaces/shop-copy") == nil {
		t.Fatal("the target namespace must be created")
	}
	secret := api.memory.get("/api/v1/namespaces/shop-copy/secrets/db")
	if str(secret, "data", "password") != "czNjcmV0" || str(secret, "metadata", "namespace") != "shop-copy" {
		t.Fatalf("restored secret=%v", secret)
	}
	if api.memory.get("/apis/apps/v1/namespaces/shop-copy/deployments/web") == nil || dig(api.memory.get("/api/v1/namespaces/shop-copy/configmaps/settings"), "metadata", "uid") != nil {
		t.Fatal("objects must be restored without cluster-assigned fields")
	}
	if _, err := service.StartRestore(ctx, admin, "c1", RestoreParams{BackupID: backup.ID, Namespace: "kube-system"}); err == nil {
		t.Fatal("system namespaces are not restore targets")
	}

	// Retention keeps the newest scheduled backups.
	schedule, err := service.SaveSchedule(ctx, admin, "c1", BackupSchedule{Namespace: "shop", EveryHours: 24, At: "03:00", Keep: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 2; index++ {
		_, task, err := service.StartBackup(ctx, admin, "c1", BackupInput{Namespace: "shop", schedule: schedule.ID})
		if err != nil {
			t.Fatal(err)
		}
		waitState(t, service, task.ID, "succeeded", "failed")
		time.Sleep(20 * time.Millisecond)
	}
	backups, _ = service.Backups(ctx, admin)
	scheduled := 0
	for _, item := range backups {
		if item.ScheduleID == schedule.ID {
			scheduled++
		}
	}
	if scheduled != 1 {
		data, _ := json.Marshal(backups)
		t.Fatalf("retention kept %d: %s", scheduled, data)
	}
	if err := service.DeleteBackup(ctx, admin, backup.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(service.BackupRoot, "c1", backup.ID)); !os.IsNotExist(err) {
		t.Fatal("deleting a backup removes its files")
	}
}

func TestBackupAndRestoreVolumes(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	service.BackupRoot = t.TempDir()
	restoreSettle = 50 * time.Millisecond
	defer func() { restoreSettle = 5 * time.Minute }()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	ctx := context.Background()
	pod := func(namespace, name, image, claim, mount string) {
		api.memory.objects["/api/v1/namespaces/"+namespace+"/pods/"+name] = map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": name, "namespace": namespace},
			"spec": map[string]any{"volumes": []any{map[string]any{"name": "v", "persistentVolumeClaim": map[string]any{"claimName": claim}}},
				"containers": []any{map[string]any{"name": "app", "image": image, "volumeMounts": []any{map[string]any{"name": "v", "mountPath": mount}}}}},
			"status": map[string]any{"phase": "Running"}}
		api.memory.objects["/api/v1/namespaces/"+namespace+"/persistentvolumeclaims/"+claim] = map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim",
			"metadata": map[string]any{"name": claim, "namespace": namespace}, "spec": map[string]any{"storageClassName": "local-path", "volumeName": "pv-1", "accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}}
	}
	pod("files", "web-0", "nginx:1.27", "html", "/usr/share/nginx/html")
	pod("db", "db-0", "docker.m.daocloud.io/library/mysql:8.4", "mysql", "/var/lib/mysql")

	run := func(namespace string) Backup {
		backup, task, err := service.StartBackup(ctx, admin, "c1", BackupInput{Namespace: namespace})
		if err != nil {
			t.Fatal(err)
		}
		if done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
			t.Fatalf("%s backup=%+v", namespace, done.Log)
		}
		backup, _ = service.Store.backup(ctx, backup.ID)
		return backup
	}
	files := run("files")
	if len(files.Volumes) != 1 || files.Volumes[0].Method != "tar" || files.Volumes[0].Raw != int64(len("DATA:web-0")) {
		t.Fatalf("files volumes=%+v", files.Volumes)
	}
	if database := run("db"); database.Volumes[0].Method != "mysql" {
		t.Fatalf("a MySQL volume must be exported by mysqldump: %+v", database.Volumes)
	}

	task, err := service.StartRestore(ctx, admin, "c1", RestoreParams{BackupID: files.ID, Namespace: "files2", StorageMap: map[string]string{"local-path": "missing-class"}})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("restore=%+v", done.Log)
	}
	claim := api.memory.get("/api/v1/namespaces/files2/persistentvolumeclaims/html")
	if claim == nil || dig(claim, "spec", "volumeName") != nil || dig(claim, "spec", "storageClassName") != nil {
		t.Fatalf("restored claim=%v (an unknown class falls back to the default)", claim)
	}
	api.memory.mu.Lock()
	defer api.memory.mu.Unlock()
	found := false
	for name, data := range api.memory.received {
		if strings.HasPrefix(name, "sp-volume-html") && string(data) == "DATA:web-0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the helper pod did not receive the volume data: %v", api.memory.received)
	}
	for path := range api.memory.objects {
		if strings.Contains(path, "/pods/sp-volume-") {
			t.Fatalf("helper pod %s was left behind", path)
		}
	}
}

// The export and import scripts parse as POSIX sh (when sh is around).
func TestDatabaseScriptsParse(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for _, method := range []string{"tar", "mysql", "postgres", "mongodb", "redis"} {
		for _, command := range [][]string{exportCommand(method, "/data"), importCommand(method, 10)} {
			if output, err := exec.Command(sh, "-n", "-c", command[2]).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s\n%s", method, err, output, command[2])
			}
		}
	}
}

func TestScheduleNextRun(t *testing.T) {
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.Local)
	hourly := BackupSchedule{Enabled: true, EveryHours: 6, LastRun: now.Add(-2 * time.Hour)}
	if next, ok := hourly.next(now); !ok || !next.Equal(now.Add(4*time.Hour)) {
		t.Fatalf("hourly next = %v", next)
	}
	daily := BackupSchedule{Enabled: true, EveryHours: 24, At: "03:00", LastRun: time.Date(2026, 10, 25, 3, 0, 5, 0, time.Local)}
	if next, ok := daily.next(now); !ok || !next.Equal(time.Date(2026, 10, 26, 3, 0, 0, 0, time.Local)) {
		t.Fatalf("daily next = %v", next)
	}
	later := BackupSchedule{Enabled: true, EveryHours: 24, At: "18:30", LastRun: time.Date(2026, 10, 24, 18, 30, 0, 0, time.Local)}
	if next, _ := later.next(now); !next.Equal(time.Date(2026, 10, 25, 18, 30, 0, 0, time.Local)) {
		t.Fatalf("later today next = %v", next)
	}
	if _, ok := (BackupSchedule{EveryHours: 6}).next(now); ok {
		t.Fatal("a disabled schedule has no next run")
	}
}
