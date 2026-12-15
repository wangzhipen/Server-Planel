package backupcenter

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

// Off-site panel restore drills ("cold backup" check). The panel's nightly
// bundle (deploy/panel-backup.sh) is copied to every enabled off-site target
// with panelBackups; panel-backup.sh already drills the local bundle once a
// week. These drills prove the copy that survives the panel server can be
// used to rebuild it: the newest uploaded copy on each such target is
// fetched back through the normal fetch path (download, authenticated
// decryption, size and checksum checks), unpacked and checked like
// panel-restore.sh does (SHA256SUMS, database dump, env file with the
// credential encryption key, certificates), and its database is restored
// into a throwaway database with panelbackup.VerifyDump. Nothing on the
// running panel changes.

const (
	PanelDrillRunning = "running"
	PanelDrillPassed  = "passed"
	PanelDrillFailed  = "failed"

	// PanelDrillDefaultIntervalDays is how often each target is drilled
	// unless the setting says otherwise.
	PanelDrillDefaultIntervalDays = 7
	panelDrillMaxIntervalDays     = 90
	panelDrillSettingsKey         = "backup.panelOffsiteDrill"

	panelDrillTimeout   = 2 * time.Hour
	panelDrillLease     = panelDrillTimeout + 30*time.Minute
	panelDrillRetention = 365 * 24 * time.Hour
	panelDrillFirstPass = 15 * time.Minute
	panelDrillPassEvery = time.Hour
	// Unpacked bundles never grow past this, whatever the archive claims.
	panelDrillMaxUnpacked = int64(64 << 30)
)

// Alert keys (source "panel"): one failure alert per target, one for "no
// drill passed lately" and one for "no off-site target takes panel bundles".
const (
	PanelDrillAlertFailed    = "panel-offsite-drill:"
	PanelDrillAlertStale     = "panel-offsite-drill-stale"
	PanelDrillAlertUncovered = "panel-offsite-uncovered"
)

// ErrPanelDrillBusy is a drill that is already running here or elsewhere.
var ErrPanelDrillBusy = fmt.Errorf("%w: a panel restore drill is already running", ErrConflict)

// PanelDrillCheck is one step of a drill.
type PanelDrillCheck struct {
	Name   string `json:"name"` // fetch | bundle | database
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// PanelDrill is one drill of one off-site copy. It never holds a secret: the
// credential key is reported as present or not.
type PanelDrill struct {
	ID            string            `json:"id"`
	TargetID      string            `json:"targetId"`
	TargetName    string            `json:"targetName"`
	CopyID        string            `json:"copyId"`
	Bundle        string            `json:"bundle"`
	RemoteKey     string            `json:"remoteKey"`
	Encrypted     bool              `json:"encrypted"`
	Trigger       string            `json:"trigger"` // scheduled | manual
	Actor         string            `json:"actor,omitempty"`
	Status        string            `json:"status"`
	StartedAt     time.Time         `json:"startedAt"`
	FinishedAt    *time.Time        `json:"finishedAt,omitempty"`
	DurationMs    int64             `json:"durationMs"`
	FetchedBytes  int64             `json:"fetchedBytes"`
	Files         int               `json:"files"`
	Checksummed   int               `json:"checksummed"`
	DumpBytes     int64             `json:"dumpBytes"`
	CredentialKey bool              `json:"credentialKey"`
	Certificates  []string          `json:"certificates"`
	Tables        int               `json:"tables"`
	Rows          map[string]int    `json:"rows,omitempty"`
	Checks        []PanelDrillCheck `json:"checks"`
	Error         string            `json:"error,omitempty"`
}

// PanelDrillSettings is how often drills run and when a lack of passing
// drills becomes an alert.
type PanelDrillSettings struct {
	IntervalDays int `json:"intervalDays"`
	StaleDays    int `json:"staleDays"`
}

// PanelDrillTarget is a target that takes panel bundles, with how its drills
// went.
type PanelDrillTarget struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	HasCopy      bool        `json:"hasCopy"`
	LastDrill    *PanelDrill `json:"lastDrill,omitempty"`
	LastPassedAt *time.Time  `json:"lastPassedAt,omitempty"`
	NextDueAt    *time.Time  `json:"nextDueAt,omitempty"`
}

// PanelDrillReport is what the backups page shows.
type PanelDrillReport struct {
	Settings PanelDrillSettings `json:"settings"`
	Targets  []PanelDrillTarget `json:"targets"`
	Drills   []PanelDrill       `json:"drills"`
	Running  bool               `json:"running"`
}

// PanelDrillAlert opens (or, Resolved, closes) one alert.
type PanelDrillAlert struct {
	Key      string
	Resolved bool
	Title    string
	Text     string
}

// PanelDrills runs the drills. Offsite and Store are required.
type PanelDrills struct {
	Offsite  *Offsite
	Store    PanelDrillStore
	Settings KV
	// DSN is the live database; the trial restore only creates and drops a
	// throwaway database next to it (the account needs CREATEDB, as
	// panel-restore.sh --verify-only does).
	DSN   string
	Tools postgres.RestoreOptions
	// WorkDir holds the fetched and unpacked bundle while a drill runs.
	WorkDir string
	// Verify restores the dump; panelbackup.VerifyDump unless a test sets it.
	Verify func(ctx context.Context, dsn, dump string, tools postgres.RestoreOptions) (panelbackup.VerifyReport, error)
	Alert  func(ctx context.Context, alert PanelDrillAlert)
	// Computers reports whether a Windows client keeps a recent copy on its
	// computer, which counts as off-site.
	Computers func(ctx context.Context) bool
	Now       func() time.Time

	owner   string
	once    sync.Once
	running sync.Mutex
	busy    bool
	wg      sync.WaitGroup
}

func (d *PanelDrills) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}

func (d *PanelDrills) id() string {
	d.once.Do(func() { d.owner = "panel-" + uuid.NewString() })
	return d.owner
}

func (d *PanelDrills) ready() error {
	if d == nil || d.Store == nil || d.Offsite == nil || d.Offsite.ready() != nil {
		return ErrUnavailable
	}
	return nil
}

// LoadSettings returns the saved interval, or the default.
func (d *PanelDrills) LoadSettings(ctx context.Context) PanelDrillSettings {
	settings := PanelDrillSettings{IntervalDays: PanelDrillDefaultIntervalDays}
	if d != nil && d.Settings != nil {
		if raw, ok, err := d.Settings.Get(ctx, panelDrillSettingsKey); err == nil && ok && raw != "" {
			var saved PanelDrillSettings
			if json.Unmarshal([]byte(raw), &saved) == nil && saved.IntervalDays >= 1 && saved.IntervalDays <= panelDrillMaxIntervalDays {
				settings.IntervalDays = saved.IntervalDays
			}
		}
	}
	// Two missed rounds, so one failed download is not yet an alert.
	settings.StaleDays = settings.IntervalDays*2 + 1
	return settings
}

// SaveSettings changes how often the drills run (1-90 days).
func (d *PanelDrills) SaveSettings(ctx context.Context, actor hosts.User, intervalDays int) (PanelDrillSettings, error) {
	if err := d.ready(); err != nil {
		return PanelDrillSettings{}, err
	}
	if err := requireAdmin(actor); err != nil {
		return PanelDrillSettings{}, err
	}
	if d.Settings == nil {
		return PanelDrillSettings{}, ErrUnavailable
	}
	if intervalDays < 1 || intervalDays > panelDrillMaxIntervalDays {
		return PanelDrillSettings{}, fmt.Errorf("%w: interval 1-%d days", ErrInvalid, panelDrillMaxIntervalDays)
	}
	raw, _ := json.Marshal(PanelDrillSettings{IntervalDays: intervalDays})
	if err := d.Settings.SetMany(ctx, map[string]string{panelDrillSettingsKey: string(raw)}); err != nil {
		return PanelDrillSettings{}, err
	}
	return d.LoadSettings(ctx), nil
}

// coveringTargets are the enabled targets that receive panel bundles.
func (d *PanelDrills) coveringTargets(ctx context.Context) ([]OffsiteTarget, error) {
	targets, err := d.Offsite.Store.ListTargets(ctx)
	if err != nil {
		return nil, err
	}
	out := []OffsiteTarget{}
	for _, target := range targets {
		if target.Enabled && target.PanelBackups {
			out = append(out, target)
		}
	}
	return out, nil
}

// newestPanelCopy is the most recently uploaded panel bundle on a target.
func (d *PanelDrills) newestPanelCopy(ctx context.Context, targetID string) (OffsiteCopy, bool) {
	copies, err := d.Offsite.Store.ListCopies(ctx, targetID)
	if err != nil {
		return OffsiteCopy{}, false
	}
	var best OffsiteCopy
	found := false
	for _, item := range copies {
		if item.Kind != copyPanel || item.State != CopyUploaded || item.UploadedAt == nil || item.Size <= 0 {
			continue
		}
		if !found || item.UploadedAt.After(*best.UploadedAt) || (item.UploadedAt.Equal(*best.UploadedAt) && item.Ref > best.Ref) {
			best, found = item, true
		}
	}
	return best, found
}

// Report lists the drills and each covering target's state. Admins only.
func (d *PanelDrills) Report(ctx context.Context, actor hosts.User, limit int) (PanelDrillReport, error) {
	if err := d.ready(); err != nil {
		return PanelDrillReport{}, err
	}
	if err := requireAdmin(actor); err != nil {
		return PanelDrillReport{}, err
	}
	settings := d.LoadSettings(ctx)
	targets, err := d.coveringTargets(ctx)
	if err != nil {
		return PanelDrillReport{}, err
	}
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	drills, err := d.Store.ListPanelDrills(ctx, "", limit)
	if err != nil {
		return PanelDrillReport{}, err
	}
	report := PanelDrillReport{Settings: settings, Targets: []PanelDrillTarget{}, Drills: drills}
	d.running.Lock()
	report.Running = d.busy
	d.running.Unlock()
	for _, target := range targets {
		entry := PanelDrillTarget{ID: target.ID, Name: target.Name}
		_, entry.HasCopy = d.newestPanelCopy(ctx, target.ID)
		history, err := d.Store.ListPanelDrills(ctx, target.ID, 50)
		if err != nil {
			return PanelDrillReport{}, err
		}
		if len(history) > 0 {
			last := history[0]
			entry.LastDrill = &last
			due := last.StartedAt.Add(time.Duration(settings.IntervalDays) * 24 * time.Hour)
			entry.NextDueAt = &due
		}
		for _, drill := range history {
			if drill.Status == PanelDrillPassed && drill.FinishedAt != nil {
				at := *drill.FinishedAt
				entry.LastPassedAt = &at
				break
			}
		}
		report.Targets = append(report.Targets, entry)
	}
	return report, nil
}

// RunNow runs a drill now, for one target or (targetID "") every covering
// target, in the background; it returns the drills as they start. Admins
// only. One run at a time per panel, and per target across panels.
func (d *PanelDrills) RunNow(ctx context.Context, actor hosts.User, targetID string) ([]PanelDrill, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	if err := requireAdmin(actor); err != nil {
		return nil, err
	}
	targets, err := d.coveringTargets(ctx)
	if err != nil {
		return nil, err
	}
	chosen := []OffsiteTarget{}
	for _, target := range targets {
		if targetID == "" || target.ID == targetID {
			chosen = append(chosen, target)
		}
	}
	if len(chosen) == 0 {
		if targetID != "" {
			return nil, fmt.Errorf("%w: the target is not enabled or does not take panel bundles", ErrInvalid)
		}
		return nil, fmt.Errorf("%w: no enabled off-site target takes panel bundles", ErrInvalid)
	}
	if !d.acquire() {
		return nil, ErrPanelDrillBusy
	}
	started := []PanelDrill{}
	for _, target := range chosen {
		item, ok := d.newestPanelCopy(ctx, target.ID)
		if !ok {
			continue
		}
		drill, claimed, err := d.begin(ctx, target, item, "manual", actor.ID)
		if err != nil || !claimed {
			continue
		}
		started = append(started, drill)
	}
	if len(started) == 0 {
		d.releaseBusy()
		for _, target := range chosen {
			if _, ok := d.newestPanelCopy(ctx, target.ID); ok {
				return nil, ErrPanelDrillBusy
			}
		}
		return nil, fmt.Errorf("%w: no uploaded panel bundle on the target yet", ErrInvalid)
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer d.releaseBusy()
		for _, drill := range started {
			d.finish(context.Background(), drill)
		}
	}()
	return started, nil
}

func (d *PanelDrills) acquire() bool {
	d.running.Lock()
	defer d.running.Unlock()
	if d.busy {
		return false
	}
	d.busy = true
	return true
}

func (d *PanelDrills) releaseBusy() {
	d.running.Lock()
	d.busy = false
	d.running.Unlock()
}

// Wait blocks until background drills started by RunNow are done (tests).
func (d *PanelDrills) Wait() { d.wg.Wait() }

// begin claims the target and records a running drill.
func (d *PanelDrills) begin(ctx context.Context, target OffsiteTarget, item OffsiteCopy, trigger, actor string) (PanelDrill, bool, error) {
	now := d.now()
	claimed, err := d.Store.ClaimPanelDrill(ctx, target.ID, d.id(), now, now.Add(panelDrillLease))
	if err != nil || !claimed {
		return PanelDrill{}, false, err
	}
	drill := PanelDrill{ID: "pdrill-" + uuid.NewString(), TargetID: target.ID, TargetName: target.Name, CopyID: item.ID, Bundle: item.Ref, RemoteKey: item.RemoteKey, Encrypted: item.Encrypted, Trigger: trigger, Actor: actor, Status: PanelDrillRunning, StartedAt: now, Certificates: []string{}, Checks: []PanelDrillCheck{}}
	if err := d.Store.SavePanelDrill(ctx, drill); err != nil {
		_ = d.Store.ReleasePanelDrill(context.WithoutCancel(ctx), target.ID, d.id())
		return PanelDrill{}, false, err
	}
	return drill, true, nil
}

// finish runs a begun drill to its end, records it, alerts and releases the
// claim.
func (d *PanelDrills) finish(ctx context.Context, drill PanelDrill) PanelDrill {
	runCtx, cancel := context.WithTimeout(ctx, panelDrillTimeout)
	started := time.Now()
	drill = d.run(runCtx, drill)
	cancel()
	finished := d.now()
	drill.FinishedAt, drill.DurationMs = &finished, time.Since(started).Milliseconds()
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if err := d.Store.SavePanelDrill(saveCtx, drill); err != nil {
		log.Printf("panel offsite drill %s: could not save the result: %v", drill.ID, err)
	}
	_ = d.Store.ReleasePanelDrill(saveCtx, drill.TargetID, d.id())
	d.alertDrill(saveCtx, drill)
	return drill
}

func (d *PanelDrills) run(ctx context.Context, drill PanelDrill) PanelDrill {
	fail := func(check, detail string) PanelDrill {
		drill.Checks = append(drill.Checks, PanelDrillCheck{Name: check, OK: false, Detail: detail})
		drill.Status, drill.Error = PanelDrillFailed, detail
		return drill
	}
	base := strings.TrimSpace(d.WorkDir)
	if base == "" {
		base = os.TempDir()
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return fail("fetch", "work directory: "+err.Error())
	}
	work, err := os.MkdirTemp(base, "panel-drill-")
	if err != nil {
		return fail("fetch", "work directory: "+err.Error())
	}
	defer os.RemoveAll(work)

	fetched, err := d.Offsite.FetchPanelCopy(ctx, drill.CopyID, work)
	if err != nil {
		return fail("fetch", "取回异地副本失败 / fetching the copy failed: "+err.Error())
	}
	if info, statErr := os.Stat(fetched); statErr == nil {
		drill.FetchedBytes = info.Size()
	}
	detail := "已取回并校验 / fetched and checked"
	if drill.Encrypted {
		detail = "已取回、解密并认证 / fetched, decrypted and authenticated"
	}
	drill.Checks = append(drill.Checks, PanelDrillCheck{Name: "fetch", OK: true, Detail: detail})

	limit := panelDrillMaxUnpacked
	free := d.Offsite.freeBytes
	if free == nil {
		free = storageFreeBytes
	}
	if available, known := free(work); known && available-backupReserve < limit {
		limit = available - backupReserve
	}
	if limit <= 0 {
		return fail("bundle", errBackupDiskFull.Error())
	}
	unpacked := filepath.Join(work, "bundle")
	if err := os.Mkdir(unpacked, 0o700); err != nil {
		return fail("bundle", err.Error())
	}
	contents, err := panelbackup.Unpack(ctx, fetched, unpacked, limit)
	drill.Files, drill.Checksummed, drill.DumpBytes, drill.CredentialKey, drill.Certificates = contents.Files, contents.Checksummed, contents.DumpBytes, contents.CredentialKey, contents.Certificates
	_ = os.Remove(fetched) // the unpacked files are all that is needed now
	if err != nil {
		return fail("bundle", err.Error())
	}
	drill.Checks = append(drill.Checks, PanelDrillCheck{Name: "bundle", OK: true, Detail: fmt.Sprintf("%d files, %d checksummed; database.dump %d bytes; credential key present; certificates: %s", contents.Files, contents.Checksummed, contents.DumpBytes, strings.Join(contents.Certificates, ", "))})

	verify := d.Verify
	if verify == nil {
		verify = panelbackup.VerifyDump
	}
	if strings.TrimSpace(d.DSN) == "" {
		return fail("database", "PANEL_DATABASE_URL is not set; the trial restore needs the panel's database server")
	}
	report, err := verify(ctx, d.DSN, contents.Dump, d.Tools)
	drill.Tables, drill.Rows = report.Tables, report.Rows
	if err != nil {
		return fail("database", err.Error())
	}
	drill.Checks = append(drill.Checks, PanelDrillCheck{Name: "database", OK: true, Detail: describeRows(report)})
	drill.Status = PanelDrillPassed
	return drill
}

func describeRows(report panelbackup.VerifyReport) string {
	parts := []string{strconv.Itoa(report.Tables) + " tables"}
	names := make([]string, 0, len(report.Rows))
	for name := range report.Rows {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s=%d", name, report.Rows[name]))
	}
	return strings.Join(parts, ", ")
}

func (d *PanelDrills) alert(ctx context.Context, alert PanelDrillAlert) {
	if d.Alert != nil {
		d.Alert(ctx, alert)
	}
}

func (d *PanelDrills) alertDrill(ctx context.Context, drill PanelDrill) {
	key := PanelDrillAlertFailed + drill.TargetID
	if drill.Status == PanelDrillPassed {
		d.alert(ctx, PanelDrillAlert{Key: key, Resolved: true})
		return
	}
	if drill.Status != PanelDrillFailed {
		return
	}
	d.alert(ctx, PanelDrillAlert{Key: key, Title: "面板异地备份恢复演练失败 / Off-site panel backup restore drill failed: " + drill.TargetName,
		Text: fmt.Sprintf("异地存储「%s」上的面板备份 %s 没能通过恢复演练：%s\n面板服务器损坏时这份副本可能无法用来重建面板，请在「备份 → 存储」查看演练记录。\nThe panel bundle %s on off-site target %q failed its restore drill: %s", drill.TargetName, drill.Bundle, drill.Error, drill.Bundle, drill.TargetName, drill.Error)})
}

// Start runs the drills in the background: a first pass a while after
// start-up, then a check every hour for targets that are due.
func (d *PanelDrills) Start(ctx context.Context) {
	if d.ready() != nil {
		return
	}
	go func() {
		timer := time.NewTimer(panelDrillFirstPass)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			d.RunDue(ctx)
			timer.Reset(panelDrillPassEvery)
		}
	}()
}

// RunDue drills every covering target whose last drill is older than the
// interval, then updates the alerts. It is safe to call at any time.
func (d *PanelDrills) RunDue(ctx context.Context) {
	if d.ready() != nil {
		return
	}
	now := d.now()
	settings := d.LoadSettings(ctx)
	targets, err := d.coveringTargets(ctx)
	if err != nil {
		return
	}
	d.recoverInterrupted(ctx, now)
	d.checkCoverage(ctx, len(targets))
	interval := time.Duration(settings.IntervalDays) * 24 * time.Hour
	if d.acquire() {
		for _, target := range targets {
			if ctx.Err() != nil {
				break
			}
			history, err := d.Store.ListPanelDrills(ctx, target.ID, 1)
			if err != nil || (len(history) > 0 && now.Sub(history[0].StartedAt) < interval) {
				continue
			}
			item, ok := d.newestPanelCopy(ctx, target.ID)
			if !ok {
				continue
			}
			drill, claimed, err := d.begin(ctx, target, item, "scheduled", "")
			if err != nil || !claimed {
				continue
			}
			d.finish(ctx, drill)
		}
		d.releaseBusy()
	}
	d.checkStale(ctx, targets, settings)
	_ = d.Store.PrunePanelDrills(ctx, now.Add(-panelDrillRetention))
}

// recoverInterrupted closes drills left running by a panel that stopped
// mid-drill; their claim has run out by then.
func (d *PanelDrills) recoverInterrupted(ctx context.Context, now time.Time) {
	drills, err := d.Store.ListPanelDrills(ctx, "", 200)
	if err != nil {
		return
	}
	for _, drill := range drills {
		if drill.Status != PanelDrillRunning || now.Sub(drill.StartedAt) < panelDrillLease {
			continue
		}
		finished := now
		drill.Status, drill.FinishedAt = PanelDrillFailed, &finished
		drill.Error = "演练被中断（面板重启或超时）/ the drill was interrupted (panel restart or timeout)"
		drill.Checks = append(drill.Checks, PanelDrillCheck{Name: "interrupted", OK: false, Detail: drill.Error})
		_ = d.Store.SavePanelDrill(ctx, drill)
	}
}

// checkCoverage alerts while the panel makes its own backups but no enabled
// off-site target takes them: losing the panel server would lose them too.
func (d *PanelDrills) checkCoverage(ctx context.Context, covering int) {
	hasBundles := false
	if d.Offsite.Panel != nil {
		if bundles, err := d.Offsite.Panel.List(); err == nil {
			hasBundles = len(bundles) > 0
		}
	}
	if covering > 0 || !hasBundles || (d.Computers != nil && d.Computers(ctx)) {
		d.alert(ctx, PanelDrillAlert{Key: PanelDrillAlertUncovered, Resolved: true})
		return
	}
	d.alert(ctx, PanelDrillAlert{Key: PanelDrillAlertUncovered, Title: "面板备份没有异地副本 / The panel's own backups are not copied off-site",
		Text: "面板每天备份自己的数据，但没有启用的异地存储勾选了「同时复制面板自身的每日灾备包」。面板服务器损坏时，这些备份会和它一起丢失。在「备份 → 存储 → 异地存储」添加或编辑一个目标，或者用桌面客户端在「系统设置 → 面板数据备份」里开启「保存到这台电脑」。\nThe panel backs up its own data every day, but no enabled off-site target takes these bundles; losing the panel server would lose them too. Add or edit a target under Backups → Storage → Offsite storage, or turn on Keep copies on this computer in the desktop client under System settings → Panel data backup."})
}

// checkStale alerts when no drill has passed for StaleDays although a
// target takes panel bundles, and closes failure alerts of targets that no
// longer take them.
func (d *PanelDrills) checkStale(ctx context.Context, targets []OffsiteTarget, settings PanelDrillSettings) {
	now := d.now()
	covering := map[string]bool{}
	var oldest time.Time
	for _, target := range targets {
		covering[target.ID] = true
		if oldest.IsZero() || target.CreatedAt.Before(oldest) {
			oldest = target.CreatedAt
		}
	}
	drills, err := d.Store.ListPanelDrills(ctx, "", 1000)
	if err != nil {
		return
	}
	var lastPass time.Time
	seen := map[string]bool{}
	for _, drill := range drills {
		if drill.Status == PanelDrillPassed && drill.FinishedAt != nil && drill.FinishedAt.After(lastPass) {
			lastPass = *drill.FinishedAt
		}
		if !seen[drill.TargetID] {
			seen[drill.TargetID] = true
			if !covering[drill.TargetID] && drill.Status == PanelDrillFailed {
				d.alert(ctx, PanelDrillAlert{Key: PanelDrillAlertFailed + drill.TargetID, Resolved: true})
			}
		}
	}
	stale := time.Duration(settings.StaleDays) * 24 * time.Hour
	since := lastPass
	if since.IsZero() {
		since = oldest
	}
	if len(targets) == 0 || now.Sub(since) <= stale {
		d.alert(ctx, PanelDrillAlert{Key: PanelDrillAlertStale, Resolved: true})
		return
	}
	text := fmt.Sprintf("已有 %d 天没有一次通过的面板异地备份恢复演练。无法证明异地副本能在面板服务器损坏后用来重建面板。请在「备份 → 存储」查看演练记录或立即演练。\nNo off-site panel restore drill has passed for %d days, so nothing proves the off-site copy can rebuild the panel. See Backups → Storage, or run a drill now.", settings.StaleDays, settings.StaleDays)
	if !lastPass.IsZero() {
		text += "\n" + "上次通过 / last passed: " + lastPass.Format(time.RFC3339)
	}
	d.alert(ctx, PanelDrillAlert{Key: PanelDrillAlertStale, Title: "面板异地备份很久没有演练通过 / No off-site panel restore drill has passed lately", Text: text})
}
