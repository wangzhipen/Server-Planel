package backupcenter

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

const drillTestKey = "drill-test-credential-key-value"

// testBundleFiles is what deploy/panel-backup.sh puts in a bundle.
func testBundleFiles(t *testing.T, dump []byte) map[string][]byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "panel"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{
		"database.dump":          dump,
		"etc/server-panel.env":   []byte("PANEL_DATABASE_URL=postgres://panel@127.0.0.1/panel\nPANEL_CREDENTIAL_ENCRYPTION_KEY=" + drillTestKey + "\n"),
		"data/tls/panel.crt":     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		"data/tls/panel.key":     pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		"manifest.json":          []byte(`{"format":1,"version":"test"}`),
		"RESTORE.txt":            []byte("restore notes"),
		"data/local-agent/agent": []byte("agent state"),
	}
}

// writeTestBundle writes a bundle and its sidecar the way panel-backup.sh
// does: ./-prefixed entries, SHA256SUMS of every file.
func writeTestBundle(t *testing.T, dir, name string, files map[string][]byte, created time.Time) string {
	t.Helper()
	names := make([]string, 0, len(files))
	for file := range files {
		names = append(names, file)
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, file := range names {
		sum := sha256.Sum256(files[file])
		fmt.Fprintf(&sums, "%s  ./%s\n", hex.EncodeToString(sum[:]), file)
	}
	var archive bytes.Buffer
	compressed := gzip.NewWriter(&archive)
	writer := tar.NewWriter(compressed)
	_ = writer.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o700})
	add := func(file string, body []byte) {
		if err := writer.WriteHeader(&tar.Header{Name: "./" + file, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range names {
		add(file, files[file])
	}
	add("SHA256SUMS", []byte(sums.String()))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, archive.Bytes(), 0o640); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archive.Bytes())
	sidecar := fmt.Sprintf(`{"version":"test","reason":"scheduled","sha256":"%s","createdAt":"%s"}`, hex.EncodeToString(sum[:]), created.UTC().Format(time.RFC3339))
	if err := os.WriteFile(path+".json", []byte(sidecar), 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}

type alertLog struct {
	mu     sync.Mutex
	alerts []PanelDrillAlert
}

func (l *alertLog) add(_ context.Context, alert PanelDrillAlert) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.alerts = append(l.alerts, alert)
}

// last is the latest alert with this key, and whether there was one.
func (l *alertLog) last(key string) (PanelDrillAlert, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.alerts) - 1; i >= 0; i-- {
		if l.alerts[i].Key == key {
			return l.alerts[i], true
		}
	}
	return PanelDrillAlert{}, false
}

type drillFixture struct {
	offsite  *Offsite
	bucket   *fakeBucket
	drills   *PanelDrills
	alerts   *alertLog
	target   OffsiteTarget
	panelDir string
	dump     []byte
	verified []byte
	now      time.Time
}

func newDrillFixture(t *testing.T, encrypt bool, files map[string][]byte) *drillFixture {
	t.Helper()
	offsite, bucket, _, _ := newOffsiteFixture(t)
	panelDir := t.TempDir()
	offsite.Panel = panelbackup.Store{Dir: panelDir}
	f := &drillFixture{offsite: offsite, bucket: bucket, alerts: &alertLog{}, panelDir: panelDir, now: time.Date(2026, 11, 20, 4, 0, 0, 0, time.UTC)}
	offsite.Now = func() time.Time { return f.now }
	ctx := context.Background()
	input := OffsiteTargetInput{OffsiteTarget: OffsiteTarget{Name: "cos", Kind: OffsiteS3, Endpoint: "https://cos.example.com", Bucket: "b", AccessKey: "AK", Encrypt: encrypt, PanelBackups: true, Enabled: true}, SecretKey: "SK"}
	if encrypt {
		input.Passphrase = "correct horse battery"
	}
	target, err := offsite.SaveTarget(ctx, offsiteAdmin, input)
	if err != nil {
		t.Fatal(err)
	}
	f.target = target
	if files == nil {
		files = testBundleFiles(t, []byte("PGDMP custom dump bytes"))
	}
	f.dump = files["database.dump"]
	path := writeTestBundle(t, panelDir, "panel-backup-20261120T032000Z.tar.gz", files, f.now.Add(-time.Hour))
	_ = os.Chtimes(path, f.now, f.now)
	offsite.Pass(ctx)
	copies, _ := offsite.Copies(ctx, target.ID)
	if len(copies) != 1 || copies[0].State != CopyUploaded {
		t.Fatalf("panel copy not uploaded: %+v", copies)
	}
	f.drills = &PanelDrills{Offsite: offsite, Store: NewMemoryPanelDrillStore(), Settings: &memoryKV{data: map[string]string{}}, DSN: "postgres://panel@127.0.0.1/panel", WorkDir: t.TempDir(), Alert: f.alerts.add, Now: func() time.Time { return f.now }}
	f.drills.Verify = func(_ context.Context, dsn, dump string, _ postgres.RestoreOptions) (panelbackup.VerifyReport, error) {
		body, err := os.ReadFile(dump)
		if err != nil {
			return panelbackup.VerifyReport{}, err
		}
		f.verified = body
		return panelbackup.VerifyReport{Tables: 42, Rows: map[string]int{"users": 2, "hosts": 3}}, nil
	}
	return f
}

func (f *drillFixture) copy(t *testing.T) OffsiteCopy {
	t.Helper()
	copies, _ := f.offsite.Copies(context.Background(), f.target.ID)
	if len(copies) != 1 {
		t.Fatalf("copies %+v", copies)
	}
	return copies[0]
}

func TestPanelDrillRestoresTheOffsiteCopyAndRecordsIt(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	ctx := context.Background()
	f.drills.RunDue(ctx)
	drills, _ := f.drills.Store.ListPanelDrills(ctx, "", 10)
	if len(drills) != 1 {
		t.Fatalf("drills %+v", drills)
	}
	drill := drills[0]
	if drill.Status != PanelDrillPassed || drill.Error != "" || drill.TargetID != f.target.ID || drill.Bundle != "panel-backup-20261120T032000Z.tar.gz" || drill.Trigger != "scheduled" || !drill.Encrypted {
		t.Fatalf("drill %+v", drill)
	}
	if len(drill.Checks) != 3 || !drill.Checks[0].OK || !drill.Checks[1].OK || !drill.Checks[2].OK {
		t.Fatalf("checks %+v", drill.Checks)
	}
	if drill.Tables != 42 || drill.Rows["hosts"] != 3 || !drill.CredentialKey || len(drill.Certificates) != 1 || drill.Checksummed != 7 || drill.FinishedAt == nil {
		t.Fatalf("report %+v", drill)
	}
	if !bytes.Equal(f.verified, f.dump) {
		t.Fatal("the trial restore did not get the dump from the off-site copy")
	}
	if raw, _ := jsonOf(drill); strings.Contains(raw, drillTestKey) {
		t.Fatal("the drill record holds the credential key")
	}
	if alert, ok := f.alerts.last(PanelDrillAlertFailed + f.target.ID); !ok || !alert.Resolved {
		t.Fatalf("failure alert %+v", alert)
	}
	for _, key := range []string{PanelDrillAlertStale, PanelDrillAlertUncovered} {
		if alert, ok := f.alerts.last(key); !ok || !alert.Resolved {
			t.Fatalf("%s: %+v", key, alert)
		}
	}
	if entries, _ := os.ReadDir(f.drills.WorkDir); len(entries) != 0 {
		t.Fatalf("work files left behind: %v", entries)
	}

	// Not due again until the interval has passed.
	f.now = f.now.Add(6 * 24 * time.Hour)
	f.drills.RunDue(ctx)
	if drills, _ = f.drills.Store.ListPanelDrills(ctx, "", 10); len(drills) != 1 {
		t.Fatalf("drilled before the interval: %d", len(drills))
	}
	f.now = f.now.Add(2 * 24 * time.Hour)
	f.drills.RunDue(ctx)
	if drills, _ = f.drills.Store.ListPanelDrills(ctx, "", 10); len(drills) != 2 {
		t.Fatalf("not drilled after the interval: %d", len(drills))
	}
	report, err := f.drills.Report(ctx, offsiteAdmin, 10)
	if err != nil || len(report.Targets) != 1 || report.Targets[0].LastDrill == nil || report.Targets[0].LastPassedAt == nil || !report.Targets[0].HasCopy || report.Settings.IntervalDays != 7 || report.Settings.StaleDays != 15 {
		t.Fatalf("report %+v, %v", report, err)
	}
}

func jsonOf(drill PanelDrill) (string, error) {
	raw, err := json.Marshal(drill)
	return string(raw), err
}

func TestPanelDrillFailsOnACorruptedEncryptedCopy(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	ctx := context.Background()
	item := f.copy(t)
	stored := f.bucket.objects[item.RemoteKey]
	damaged := append([]byte(nil), stored...)
	damaged[len(damaged)/2] ^= 0xff
	f.bucket.objects[item.RemoteKey] = damaged
	f.drills.RunDue(ctx)
	drills, _ := f.drills.Store.ListPanelDrills(ctx, "", 10)
	if len(drills) != 1 || drills[0].Status != PanelDrillFailed || drills[0].Checks[0].Name != "fetch" || drills[0].Checks[0].OK {
		t.Fatalf("drill %+v", drills)
	}
	if f.verified != nil {
		t.Fatal("a copy that does not decrypt reached the trial restore")
	}
	alert, ok := f.alerts.last(PanelDrillAlertFailed + f.target.ID)
	if !ok || alert.Resolved || !strings.Contains(alert.Title, "cos") || !strings.Contains(alert.Text, item.Ref) {
		t.Fatalf("alert %+v", alert)
	}

	// The next good drill closes the alert.
	f.bucket.objects[item.RemoteKey] = stored
	f.now = f.now.Add(8 * 24 * time.Hour)
	f.drills.RunDue(ctx)
	if alert, _ := f.alerts.last(PanelDrillAlertFailed + f.target.ID); !alert.Resolved {
		t.Fatalf("alert not closed: %+v", alert)
	}
}

func TestPanelDrillFailsWithTheWrongPassphrase(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	ctx := context.Background()
	// The passphrase is changed after the copy was made, and the key it was
	// made with is lost: the copy can no longer be decrypted.
	_, sealed, _ := f.offsite.Store.GetTarget(ctx, f.target.ID)
	secret, _ := f.offsite.secret(sealed)
	secret.Keys = map[string]string{secret.CurrentKey: "another passphrase"}
	resealed, _ := f.offsite.seal(secret)
	_ = f.offsite.Store.SaveTarget(ctx, f.target, resealed)
	f.drills.RunDue(ctx)
	drills, _ := f.drills.Store.ListPanelDrills(ctx, "", 10)
	if len(drills) != 1 || drills[0].Status != PanelDrillFailed || !strings.Contains(drills[0].Error, "passphrase") {
		t.Fatalf("drill %+v", drills)
	}
}

func TestPanelDrillCatchesAChangedPlainCopy(t *testing.T) {
	f := newDrillFixture(t, false, nil)
	ctx := context.Background()
	item := f.copy(t)
	stored := f.bucket.objects[item.RemoteKey]
	damaged := append([]byte(nil), stored...)
	damaged[len(damaged)-10] ^= 0x01
	f.bucket.objects[item.RemoteKey] = damaged
	f.drills.RunDue(ctx)
	drills, _ := f.drills.Store.ListPanelDrills(ctx, "", 10)
	if len(drills) != 1 || drills[0].Status != PanelDrillFailed || !strings.Contains(drills[0].Error, ErrChecksum.Error()) {
		t.Fatalf("drill %+v", drills)
	}
	if copied := f.copy(t); copied.State != CopyFailed {
		t.Fatalf("a copy that does not match was not marked failed: %+v", copied)
	}
}

func TestPanelDrillRequiresWhatARebuildNeeds(t *testing.T) {
	for name, change := range map[string]func(map[string][]byte){
		"no credential key": func(files map[string][]byte) {
			files["etc/server-panel.env"] = []byte("PANEL_DATABASE_URL=postgres://x\nPANEL_CREDENTIAL_ENCRYPTION_KEY=\n")
		},
		"no dump": func(files map[string][]byte) { delete(files, "database.dump") },
		"no certificates": func(files map[string][]byte) {
			delete(files, "data/tls/panel.crt")
			delete(files, "data/tls/panel.key")
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := testBundleFiles(t, []byte("PGDMP dump"))
			change(files)
			f := newDrillFixture(t, true, files)
			f.drills.RunDue(context.Background())
			drills, _ := f.drills.Store.ListPanelDrills(context.Background(), "", 10)
			if len(drills) != 1 || drills[0].Status != PanelDrillFailed || drills[0].Checks[len(drills[0].Checks)-1].Name != "bundle" {
				t.Fatalf("drill %+v", drills)
			}
			if strings.Contains(drills[0].Error, drillTestKey) {
				t.Fatal("the error shows the key")
			}
			if f.verified != nil {
				t.Fatal("an incomplete bundle reached the trial restore")
			}
		})
	}
}

func TestPanelDrillReportsAFailedTrialRestore(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	f.drills.Verify = func(context.Context, string, string, postgres.RestoreOptions) (panelbackup.VerifyReport, error) {
		return panelbackup.VerifyReport{}, errors.New("备份无法恢复：PostgreSQL restore failed")
	}
	f.drills.RunDue(context.Background())
	drills, _ := f.drills.Store.ListPanelDrills(context.Background(), "", 10)
	if len(drills) != 1 || drills[0].Status != PanelDrillFailed || drills[0].Checks[2].Name != "database" || drills[0].Checks[1].OK != true {
		t.Fatalf("drill %+v", drills)
	}
	if alert, ok := f.alerts.last(PanelDrillAlertFailed + f.target.ID); !ok || alert.Resolved {
		t.Fatalf("alert %+v", alert)
	}
}

func TestPanelDrillAlertsWithoutCoverageOrPassingDrills(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	ctx := context.Background()
	f.drills.Verify = func(context.Context, string, string, postgres.RestoreOptions) (panelbackup.VerifyReport, error) {
		return panelbackup.VerifyReport{}, errors.New("restore failed")
	}
	// Failing every week: once the target has been there for StaleDays with
	// no passing drill, that alerts too.
	for day := 0; day <= 16; day += 8 {
		f.drills.RunDue(ctx)
		f.now = f.now.Add(8 * 24 * time.Hour)
	}
	if alert, ok := f.alerts.last(PanelDrillAlertStale); !ok || alert.Resolved {
		t.Fatalf("stale alert %+v", alert)
	}
	// The target stops taking panel bundles: its failure alert closes and
	// the panel's bundles are no longer copied anywhere.
	target := f.target
	target.PanelBackups = false
	_ = f.offsite.Store.SaveTarget(ctx, target, func() string { _, s, _ := f.offsite.Store.GetTarget(ctx, target.ID); return s }())
	f.drills.RunDue(ctx)
	if alert, _ := f.alerts.last(PanelDrillAlertFailed + f.target.ID); !alert.Resolved {
		t.Fatalf("failure alert of a target that no longer takes bundles: %+v", alert)
	}
	if alert, ok := f.alerts.last(PanelDrillAlertUncovered); !ok || alert.Resolved {
		t.Fatalf("uncovered alert %+v", alert)
	}
	if alert, _ := f.alerts.last(PanelDrillAlertStale); !alert.Resolved {
		t.Fatalf("stale alert without a covering target: %+v", alert)
	}
}

func TestPanelDrillRunNowIsAdminOnlyAndOneAtATime(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	ctx := context.Background()
	if _, err := f.drills.RunNow(ctx, hosts.User{ID: "u2", Role: "user"}, ""); !errors.Is(err, ErrRestoreNotAllowed) {
		t.Fatalf("member: %v", err)
	}
	if _, err := f.drills.Report(ctx, hosts.User{ID: "u2", Role: "user"}, 10); !errors.Is(err, ErrRestoreNotAllowed) {
		t.Fatalf("member report: %v", err)
	}
	if _, err := f.drills.RunNow(ctx, offsiteAdmin, "offsite-unknown"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown target: %v", err)
	}
	// Another panel process holds this target's claim.
	if ok, _ := f.drills.Store.ClaimPanelDrill(ctx, f.target.ID, "other-panel", f.now, f.now.Add(time.Hour)); !ok {
		t.Fatal("claim")
	}
	if _, err := f.drills.RunNow(ctx, offsiteAdmin, ""); !errors.Is(err, ErrPanelDrillBusy) {
		t.Fatalf("claimed elsewhere: %v", err)
	}
	_ = f.drills.Store.ReleasePanelDrill(ctx, f.target.ID, "other-panel")
	started, err := f.drills.RunNow(ctx, offsiteAdmin, f.target.ID)
	if err != nil || len(started) != 1 || started[0].Status != PanelDrillRunning || started[0].Trigger != "manual" || started[0].Actor != offsiteAdmin.ID {
		t.Fatalf("started %+v, %v", started, err)
	}
	f.drills.Wait()
	drills, _ := f.drills.Store.ListPanelDrills(ctx, "", 10)
	if len(drills) != 1 || drills[0].Status != PanelDrillPassed {
		t.Fatalf("drills %+v", drills)
	}
	// Busy in this process.
	f.drills.acquire()
	if _, err := f.drills.RunNow(ctx, offsiteAdmin, ""); !errors.Is(err, ErrPanelDrillBusy) {
		t.Fatalf("busy: %v", err)
	}
	f.drills.releaseBusy()
}

func TestPanelDrillRecoversADrillCutOffByARestart(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	ctx := context.Background()
	_ = f.drills.Store.SavePanelDrill(ctx, PanelDrill{ID: "pdrill-old", TargetID: f.target.ID, Status: PanelDrillRunning, StartedAt: f.now.Add(-panelDrillLease - time.Minute)})
	f.drills.RunDue(ctx)
	drills, _ := f.drills.Store.ListPanelDrills(ctx, f.target.ID, 10)
	statuses := map[string]string{}
	for _, drill := range drills {
		statuses[drill.ID] = drill.Status
	}
	if statuses["pdrill-old"] != PanelDrillFailed {
		t.Fatalf("interrupted drill %v", statuses)
	}
}

func TestPanelDrillSettings(t *testing.T) {
	f := newDrillFixture(t, true, nil)
	ctx := context.Background()
	if _, err := f.drills.SaveSettings(ctx, hosts.User{ID: "u2", Role: "user"}, 3); !errors.Is(err, ErrRestoreNotAllowed) {
		t.Fatal(err)
	}
	for _, bad := range []int{0, 91} {
		if _, err := f.drills.SaveSettings(ctx, offsiteAdmin, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%d: %v", bad, err)
		}
	}
	settings, err := f.drills.SaveSettings(ctx, offsiteAdmin, 3)
	if err != nil || settings.IntervalDays != 3 || settings.StaleDays != 7 {
		t.Fatalf("%+v %v", settings, err)
	}
	f.drills.RunDue(ctx)
	f.now = f.now.Add(4 * 24 * time.Hour)
	f.drills.RunDue(ctx)
	if drills, _ := f.drills.Store.ListPanelDrills(ctx, "", 10); len(drills) != 2 {
		t.Fatalf("interval of 3 days: %d drills", len(drills))
	}
}

func TestSQLPanelDrillStoreClaimsAndHistory(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "drills.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exercisePanelDrillStore(t, NewSQLPanelDrillStore(db))
}

// exercisePanelDrillStore runs the claim and history contract on a store
// (SQLite here, PostgreSQL through the panel's SQL bridge in the
// integration test).
func exercisePanelDrillStore(t *testing.T, store PanelDrillStore) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 4, 0, 0, 0, time.UTC)
	if ok, err := store.ClaimPanelDrill(ctx, "t1", "a", now, now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("first claim %v %v", ok, err)
	}
	if ok, _ := store.ClaimPanelDrill(ctx, "t1", "b", now.Add(time.Minute), now.Add(2*time.Hour)); ok {
		t.Fatal("a second owner took a live claim")
	}
	if ok, _ := store.ClaimPanelDrill(ctx, "t1", "a", now.Add(time.Minute), now.Add(2*time.Hour)); !ok {
		t.Fatal("the owner could not renew")
	}
	if ok, _ := store.ClaimPanelDrill(ctx, "t1", "b", now.Add(3*time.Hour), now.Add(4*time.Hour)); !ok {
		t.Fatal("an expired claim was not taken over")
	}
	_ = store.ReleasePanelDrill(ctx, "t1", "a") // not the owner any more
	if ok, _ := store.ClaimPanelDrill(ctx, "t1", "a", now.Add(3*time.Hour), now.Add(4*time.Hour)); ok {
		t.Fatal("a stale owner released someone else's claim")
	}
	_ = store.ReleasePanelDrill(ctx, "t1", "b")
	if ok, _ := store.ClaimPanelDrill(ctx, "t1", "a", now.Add(3*time.Hour), now.Add(4*time.Hour)); !ok {
		t.Fatal("released claim not free")
	}
	finished := now.Add(time.Minute)
	first := PanelDrill{ID: "p1", TargetID: "t1", Status: PanelDrillRunning, StartedAt: now}
	if err := store.SavePanelDrill(ctx, first); err != nil {
		t.Fatal(err)
	}
	first.Status, first.FinishedAt, first.Rows = PanelDrillPassed, &finished, map[string]int{"users": 1}
	if err := store.SavePanelDrill(ctx, first); err != nil {
		t.Fatal(err)
	}
	_ = store.SavePanelDrill(ctx, PanelDrill{ID: "p2", TargetID: "t2", Status: PanelDrillFailed, StartedAt: now.Add(time.Hour)})
	all, err := store.ListPanelDrills(ctx, "", 10)
	if err != nil || len(all) != 2 || all[0].ID != "p2" || all[1].Status != PanelDrillPassed || all[1].Rows["users"] != 1 {
		t.Fatalf("list %+v %v", all, err)
	}
	if one, _ := store.ListPanelDrills(ctx, "t1", 10); len(one) != 1 {
		t.Fatalf("by target %+v", one)
	}
	_ = store.PrunePanelDrills(ctx, now.Add(30*time.Minute))
	if all, _ = store.ListPanelDrills(ctx, "", 10); len(all) != 1 || all[0].ID != "p2" {
		t.Fatalf("after prune %+v", all)
	}
}
