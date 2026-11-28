//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// The lab keeps virtual machines on this computer: their disks, CPUs and
// memory are this computer's, so a panel server with little to spare can still
// have a row of test machines. Each machine installs the panel's Agent on its
// first boot and from then on is an ordinary host in the panel (metrics,
// addresses, terminal, files, Docker, K8s nodes...), while the lab here owns
// the machine itself: its power, disks and console.
//
// Everything lives under %LOCALAPPDATA%\ServerPanel\vmlab:
//
//	lab.json             lab settings (QEMU path, the CPU model that works)
//	lab_ed25519(.pub)    the key the lab logs in to its machines with
//	known_hosts          their host keys, one alias per machine
//	images\              downloaded base images, read-only
//	vms\<id>\            vm.json, disk.qcow2 (on top of a base image),
//	                     seed.iso (first-boot settings), qemu.log

type labVM struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ImageID  string `json:"imageId"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memoryMb"`
	DiskGB   int    `json:"diskGb"`
	Username string `json:"username"`
	Password bool   `json:"password"` // a password was set
	// PasswordHash is the password as /etc/shadow keeps it ("$6$"), for
	// rewriting the seed; never the text. The page is not sent it.
	PasswordHash string `json:"passwordHash,omitempty"`
	// RestartNeeded: CPUs or memory changed while it ran; they apply at the next start.
	RestartNeeded bool      `json:"restartNeeded,omitempty"`
	Agent         bool      `json:"agent"` // the panel's Agent is installed on first boot
	PanelID       string    `json:"panelId,omitempty"`
	PanelName     string    `json:"panelName,omitempty"`
	MAC           string    `json:"mac"`
	Autostart     bool      `json:"autostart"`
	CreatedAt     time.Time `json:"createdAt"`
	Note          string    `json:"note,omitempty"`
	// Group lists machines together on the page ("" is ungrouped).
	Group   string       `json:"group,omitempty"`
	History []labHistory `json:"history,omitempty"`
	// Standalone: the disk holds the whole system and reads no base image
	// (an imported machine).
	Standalone bool `json:"standalone,omitempty"`
	// Isolated: started without a network, for a clone's first boot while
	// it is given its own identity.
	Isolated bool `json:"isolated,omitempty"`
	// LabIP is its address on the lab network (a second card), "" when
	// it is not on it; LabNetPending: the card is set up inside at its next start.
	LabIP         string `json:"labIp,omitempty"`
	LabNetPending bool   `json:"labNetPending,omitempty"`

	// Want is "running" from a start until someone (a person or the guest
	// itself) shuts the machine down. A machine that wants to run is brought
	// back after a crash and when the client starts after Windows restarts.
	Want        string       `json:"want,omitempty"`
	Event       string       `json:"event,omitempty"` // the last thing the lab did on its own
	EventDetail string       `json:"eventDetail,omitempty"`
	EventAt     time.Time    `json:"eventAt,omitempty"`
	Restarts    []time.Time  `json:"restarts,omitempty"` // recent restarts after crashes
	Forwards    []labForward `json:"forwards,omitempty"`

	// While it runs. The ports are kept between starts while they are free,
	// so an SSH client set up once keeps working.
	PID        int `json:"pid,omitempty"`
	QMPPort    int `json:"qmpPort,omitempty"`
	SerialPort int `json:"serialPort,omitempty"`
	AgentPort  int `json:"agentPort,omitempty"` // qemu-guest-agent inside the machine
	// One snapshot a day while it runs, the newest three kept (the old
	// switch; SnapshotEvery and SnapshotKeep replace it).
	AutoSnapshots bool `json:"autoSnapshots,omitempty"`
	// SnapshotEvery is "daily" or "weekly" for automatic snapshots while it
	// runs, SnapshotKeep how many of them stay.
	SnapshotEvery string `json:"snapshotEvery,omitempty"`
	SnapshotKeep  int    `json:"snapshotKeep,omitempty"`
	// SnapshotNotes are what the user wrote about each snapshot, by name.
	SnapshotNotes map[string]string `json:"snapshotNotes,omitempty"`
	// IdleMinutes > 0 pauses (IdleAction "pause") or shuts down ("shutdown")
	// the machine after that long idle.
	IdleMinutes int    `json:"idleMinutes,omitempty"`
	IdleAction  string `json:"idleAction,omitempty"`
	// Template is the template whose disk this one reads ("" for an image).
	Template string `json:"template,omitempty"`
	// Script runs once inside, as root, on the first boot.
	Script    string        `json:"script,omitempty"`
	DataDisks []labDataDisk `json:"dataDisks,omitempty"`
	// AutostartOrder: machines that start with the computer start in this
	// order (lower first), the lab's delay apart.
	AutostartOrder int `json:"autostartOrder,omitempty"`
	// DeletedAt: in the recycle bin since then.
	DeletedAt time.Time `json:"deletedAt,omitempty"`
	// Building: a temporary copy a template is being made from; not listed.
	// Drill: made by a panel for a restore drill (the drill's id); only
	// these may be deleted by a panel's drill.delete.
	Drill     string    `json:"drill,omitempty"`
	Building  bool      `json:"building,omitempty"`
	SSHPort   int       `json:"sshPort,omitempty"`
	Accel     string    `json:"accel,omitempty"`
	StartedAt time.Time `json:"startedAt,omitempty"`
}

type labSettings struct {
	QEMUPath string `json:"qemuPath,omitempty"`
	// WHPXCPU is the CPU model that last started under WHPX on this computer.
	WHPXCPU string `json:"whpxCpu,omitempty"`
	// StorageDir holds images/ and vms/ when they are not in the data folder.
	StorageDir string `json:"storageDir,omitempty"`
	// PlatformEnabledAt: the Hypervisor Platform was turned on here; it works after Windows restarts.
	PlatformEnabledAt time.Time `json:"platformEnabledAt,omitempty"`
	// DefenderExcluded is the folder Defender was told to skip.
	DefenderExcluded string `json:"defenderExcluded,omitempty"`
	// SwitchPort is the lab network switch's port on the loopback.
	SwitchPort int `json:"switchPort,omitempty"`
	// ComputerID names this computer to the panels it reports its machines to.
	ComputerID string `json:"computerId,omitempty"`
	// AutostartBoot is the Windows boot whose machines set to start with the
	// computer were already started.
	AutostartBoot time.Time `json:"autostartBoot,omitempty"`
	// AutostartDelaySec is the wait between machines starting with the
	// computer (0: the default, labAutostartDelay).
	AutostartDelaySec int `json:"autostartDelaySec,omitempty"`
	// Scenarios are the scenarios built here.
	Scenarios []labScenarioRun `json:"scenarios,omitempty"`
}

type labJob struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"` // engine, image, create, enroll
	Target   string    `json:"target"`
	State    string    `json:"state"` // running, done, failed
	Progress float64   `json:"progress"`
	Message  string    `json:"message"`
	Error    string    `json:"error,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
	// Cancellable jobs (downloads and creations) can be stopped by the user.
	Cancellable bool `json:"cancellable,omitempty"`
	// quiet jobs are part of a larger one, which is told about instead.
	quiet  bool
	cancel context.CancelCauseFunc
}

// errLabCancelled is why a job the user stopped ended.
var errLabCancelled = errors.New("cancelled")

// cancelledByUser reports whether the job's context ended because the user
// stopped it (not a timeout or the client closing).
func cancelledByUser(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errLabCancelled)
}

// cancelJob stops a running download or creation (V-01).
func (l *Lab) cancelJob(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, job := range l.jobs {
		if job.ID != id {
			continue
		}
		if job.State != "running" || job.cancel == nil || !job.Cancellable {
			return errors.New("this task cannot be cancelled")
		}
		job.cancel(errLabCancelled)
		job.Message = "Cancelling"
		return nil
	}
	return errors.New("no such task")
}

type Lab struct {
	root     string
	mu       sync.Mutex
	vmMu     sync.Mutex          // held while a machine's vm.json is read and rewritten
	keyMu    sync.Mutex          // held while the lab key is read or made (V-05)
	ending   atomic.Bool         // Windows is ending the session
	watching atomic.Bool         // this client looks after the machines (holds the watch mutex)
	beats    map[string]*labBeat // guest-agent heartbeats; the watchdog's own
	// notify raises a notification on this computer (Chinese and English
	// title and body, severity); set by the client, nil in tests.
	notify func(titleZh, bodyZh, titleEn, bodyEn, severity string)
	// autostart turns the client's start with Windows on or off; set by the client.
	autostart func(on bool) error
	settings  labSettings
	jobs      []*labJob
	busy      map[string]string // machine or image ID -> what is happening to it
	engine    labEngine
	checked   time.Time
}

var (
	labOnce     sync.Once
	labInstance *Lab
)

func theLab() *Lab {
	labOnce.Do(func() {
		labInstance = newLab(filepath.Join(dataDir(), "vmlab"))
	})
	return labInstance
}

func newLab(root string) *Lab {
	lab := &Lab{root: root, busy: map[string]string{}}
	if data, err := os.ReadFile(filepath.Join(root, "lab.json")); err == nil {
		_ = json.Unmarshal(data, &lab.settings)
	}
	return lab
}

func (l *Lab) saveSettings() error {
	if err := os.MkdirAll(l.root, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(l.settings, "", "  ")
	return writeFileAtomic(filepath.Join(l.root, "lab.json"), data)
}

func writeFileAtomic(path string, data []byte) error {
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// ---- engine ----

// refreshEngine looks for QEMU and the hypervisor again; cheap enough to do on
// every state read, but not more than every few seconds.
func (l *Lab) refreshEngine(force bool) labEngine {
	l.mu.Lock()
	if !force && time.Since(l.checked) < 5*time.Second {
		engine := l.engine
		l.mu.Unlock()
		return engine
	}
	configured := l.settings.QEMUPath
	l.mu.Unlock()

	engine := labEngine{CPUs: runtime.NumCPU(), InstallMB: qemuInstallerSizeMB}
	engine.MemoryMB, engine.FreeMB = physicalMemory()
	_ = os.MkdirAll(l.root, 0o700)
	storage := l.storage()
	_ = os.MkdirAll(storage, 0o700)
	engine.DiskFree = diskFreeMB(storage)
	engine.WHPX = whpxAvailable()
	engine.Accel = "tcg"
	if engine.WHPX {
		engine.Accel = "whpx"
	}
	if path, ok := findQEMU(configured); ok {
		engine.Found, engine.Path = true, path
		l.mu.Lock()
		cached := l.engine
		l.mu.Unlock()
		if cached.Path == path && cached.Version != "" {
			engine.Version = cached.Version
		} else {
			engine.Version = qemuVersion(path)
		}
	}
	l.mu.Lock()
	l.engine, l.checked = engine, time.Now()
	l.mu.Unlock()
	return engine
}

// ---- jobs ----

func (l *Lab) startJob(kind, target, message string, run func(ctx context.Context, job *labJob) error) (*labJob, error) {
	l.mu.Lock()
	if doing, ok := l.busy[target]; ok {
		l.mu.Unlock()
		return nil, fmt.Errorf("%s is busy: %s", target, doing)
	}
	// Moving the lab's files excludes everything else, both ways.
	if _, moving := l.busy[labStorageTarget]; moving {
		l.mu.Unlock()
		return nil, errors.New("the lab is moving to another folder; wait until it finishes")
	}
	if target == labStorageTarget && len(l.busy) > 0 {
		l.mu.Unlock()
		return nil, errors.New("wait for the running downloads and tasks to finish first")
	}
	timed, stop := context.WithTimeout(context.Background(), 3*time.Hour)
	ctx, cancel := context.WithCancelCause(timed)
	job := &labJob{ID: shortID(), Kind: kind, Target: target, State: "running", Message: message, Started: time.Now(), Cancellable: kind == "image" || kind == "create", cancel: cancel}
	l.busy[target] = message
	l.jobs = append(l.jobs, job)
	if len(l.jobs) > 100 {
		l.jobs = l.jobs[len(l.jobs)-100:]
	}
	l.mu.Unlock()
	go func() {
		defer stop()
		defer cancel(nil)
		err := run(ctx, job)
		l.mu.Lock()
		delete(l.busy, target)
		job.Finished = time.Now()
		entry := labHistory{Kind: "job:" + kind, Detail: job.Message}
		if err != nil && cancelledByUser(ctx) {
			job.State, job.Error, job.Message = "cancelled", "", "Cancelled"
			entry.Detail = "cancelled"
		} else if err != nil {
			job.State, job.Error = "failed", err.Error()
			entry.Detail, entry.Failed = job.Error, true
		} else {
			job.State, job.Progress = "done", 1
		}
		l.mu.Unlock()
		l.remember(target, entry)
		l.notifyJob(*job)
	}()
	return job, nil
}

func (l *Lab) report(job *labJob, progress float64, message string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if progress >= 0 {
		job.Progress = progress
	}
	if message != "" {
		job.Message = message
	}
}

func (l *Lab) jobList() []labJob {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]labJob, 0, len(l.jobs))
	for index := len(l.jobs) - 1; index >= 0; index-- {
		out = append(out, *l.jobs[index])
	}
	return out
}

func (l *Lab) isBusy(target string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.busy[target]
	return ok
}

func shortID() string {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// ---- engine install ----

// installEngine puts QEMU in place: the QEMU pack from beside the program or
// from the panel (no administrator prompt), else the official installer.
func (l *Lab) installEngine(gateway *Gateway) (*labJob, error) {
	return l.startJob("engine", "engine", "Downloading QEMU", func(ctx context.Context, job *labJob) error {
		packErr := l.installQEMUPack(ctx, job, gateway)
		if packErr == nil {
			if engine := l.refreshEngine(true); engine.Found {
				return nil
			}
			packErr = errors.New("qemu-system-x86_64.exe was not found after unpacking")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logf("vmlab: QEMU pack: %v; using the official installer", packErr)
		cache := filepath.Join(l.root, "cache")
		if err := os.MkdirAll(cache, 0o700); err != nil {
			return err
		}
		installer := filepath.Join(cache, "qemu-w64-setup-"+qemuInstallerVersion+".exe")
		if err := fetchVerified(ctx, []string{qemuInstallerURL}, sameSum(qemuInstallerSHA512), installer, func(done, total int64, _ string) {
			if total > 0 {
				l.report(job, 0.9*float64(done)/float64(total), fmt.Sprintf("Downloading QEMU (%d / %d MB)", done>>20, total>>20))
			}
		}); err != nil {
			return fmt.Errorf("could not download QEMU: %w", err)
		}
		l.report(job, 0.92, "Installing QEMU (approve the Windows prompt)")
		if err := runElevated(ctx, installer, "/S"); err != nil {
			return err
		}
		os.Remove(installer)
		if engine := l.refreshEngine(true); !engine.Found {
			return errors.New("QEMU was installed but qemu-system-x86_64.exe was not found")
		}
		return nil
	})
}

// ---- images ----

type labImageState struct {
	labImage
	Cached bool  `json:"cached"`
	SizeOn int64 `json:"bytes,omitempty"`
	Busy   bool  `json:"busy"`
	// Found is a downloaded copy elsewhere on this computer, ready to import.
	Found string `json:"found,omitempty"`
}

func (l *Lab) images() []labImageState {
	var out []labImageState
	for _, image := range labCatalog() {
		state := labImageState{labImage: image, Busy: l.isBusy("image:" + image.ID)}
		if info, err := os.Stat(l.imagePath(image)); err == nil && imageFileValid(l.imagePath(image)) {
			state.Cached, state.SizeOn = true, info.Size()
		} else if !state.Busy {
			state.Found = findImageFile(image, l.localImageDirs())
		}
		out = append(out, state)
	}
	return out
}

// labImageLocks: machines created together wait for one download of
// their image instead of each fetching it into the same file.
var labImageLocks sync.Map

// ensureImage downloads an image unless it is already here.
func (l *Lab) ensureImage(ctx context.Context, image labImage, job *labJob, from, to float64) error {
	target := l.imagePath(image)
	lock, _ := labImageLocks.LoadOrStore(target, &sync.Mutex{})
	if !lock.(*sync.Mutex).TryLock() {
		l.report(job, from, "Waiting for the download of "+image.Name)
		lock.(*sync.Mutex).Lock()
	}
	defer lock.(*sync.Mutex).Unlock()
	if _, err := os.Stat(target); err == nil {
		if imageFileValid(target) {
			return nil
		}
		// Not a disk image (an error page saved in its place, say): fetch it again.
		_ = os.Remove(target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	// A copy already downloaded elsewhere on this computer (the image card
	// says "found") is imported instead of downloaded again (V-02). One
	// that fails its check is left where it is and the image downloaded.
	if found := findImageFile(image, l.localImageDirs()); found != "" {
		err := l.importFrom(ctx, job, image, found, target, from, to, true)
		if err == nil || ctx.Err() != nil {
			return err
		}
		logf("vmlab: %s found at %s but not imported, downloading instead: %v", image.ID, found, err)
	}
	l.report(job, from, "Reading the published checksum of "+image.Name)
	sums, err := sourceSums(ctx, image)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		return fmt.Errorf("could not download %s: no source gave its checksum (%v)", image.File, err)
	}
	err = fetchVerified(ctx, image.Sources, func(source string) string { return sums[source] }, target, func(done, total int64, source string) {
		if total > 0 {
			l.report(job, from+(to-from)*float64(done)/float64(total), fmt.Sprintf("Downloading %s from %s (%d / %d MB)", image.Name, source, done>>20, total>>20))
		}
	})
	// A download the user stopped leaves nothing behind; one cut off by a
	// timeout keeps its part file to resume from.
	if err != nil && cancelledByUser(ctx) {
		_ = os.Remove(target + ".part")
	}
	if err != nil && ctx.Err() == nil {
		// Says which file, so the person can fetch it in a browser and import it.
		return fmt.Errorf("could not download %s from any source (%v)", image.File, err)
	}
	return err
}

func (l *Lab) downloadImage(id string) (*labJob, error) {
	image, ok := labImageByID(id)
	if !ok {
		return nil, errors.New("unknown image")
	}
	return l.startJob("image", "image:"+id, "Downloading "+image.Name, func(ctx context.Context, job *labJob) error {
		return l.ensureImage(ctx, image, job, 0, 1)
	})
}

func (l *Lab) removeImage(id string) error {
	image, ok := labImageByID(id)
	if !ok {
		return errors.New("unknown image")
	}
	if l.isBusy("image:" + id) {
		return errors.New("the image is being downloaded")
	}
	if l.isBusy(labStorageTarget) {
		return errors.New("the lab is moving to another folder; wait until it finishes")
	}
	for _, vm := range l.machines() {
		if vm.ImageID == id && !vm.Standalone {
			return fmt.Errorf("machine %s is built on this image; delete it first", vm.Name)
		}
	}
	for _, vm := range l.trashed() {
		if vm.ImageID == id && !vm.Standalone {
			return fmt.Errorf("machine %s in the recycle bin is built on this image; empty it from the recycle bin first", vm.Name)
		}
	}
	for _, template := range l.templates() {
		if template.ImageID == id && !template.Standalone {
			return fmt.Errorf("template %s is built on this image; delete it first", template.Name)
		}
	}
	err := os.Remove(l.imagePath(image))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ---- machines on disk ----

func (l *Lab) vmDir(id string) string { return filepath.Join(l.storage(), "vms", id) }

var labIDPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)

func (l *Lab) machines() []labVM {
	entries, _ := os.ReadDir(filepath.Join(l.storage(), "vms"))
	var out []labVM
	for _, entry := range entries {
		if !entry.IsDir() || !labIDPattern.MatchString(entry.Name()) {
			continue
		}
		if vm, err := l.machine(entry.Name()); err == nil {
			out = append(out, vm)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
	return out
}

func (l *Lab) machine(id string) (labVM, error) {
	if !labIDPattern.MatchString(id) {
		return labVM{}, errors.New("unknown machine")
	}
	data, err := os.ReadFile(filepath.Join(l.vmDir(id), "vm.json"))
	if err != nil {
		return labVM{}, errors.New("unknown machine")
	}
	var vm labVM
	if err := json.Unmarshal(data, &vm); err != nil || vm.ID != id {
		return labVM{}, errors.New("the machine's settings are damaged")
	}
	return vm, nil
}

func (l *Lab) saveMachine(vm labVM) error {
	if err := os.MkdirAll(l.vmDir(vm.ID), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(vm, "", "  ")
	return writeFileAtomic(filepath.Join(l.vmDir(vm.ID), "vm.json"), data)
}

// ---- create ----

type labCreateRequest struct {
	Name         string `json:"name"`
	ImageID      string `json:"imageId"`
	CPUs         int    `json:"cpus"`
	MemoryMB     int    `json:"memoryMb"`
	DiskGB       int    `json:"diskGb"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	AgentCommand string `json:"agentCommand"`
	Start        bool   `json:"start"`
	Autostart    bool   `json:"autostart"`
	LabNetwork   bool   `json:"labNetwork"`
	Group        string `json:"group,omitempty"`
	// Template makes the machine from a template instead of an image.
	Template string `json:"template,omitempty"`
	// Script runs once inside, as root, on the first boot.
	Script string `json:"script,omitempty"`
	// labIP is an address a scenario chose for the machine.
	labIP string
	// drill marks a machine a panel made for a restore drill.
	drill string
}

// labScriptLimit is the largest first-boot script, in bytes.
const labScriptLimit = 32 << 10

var (
	labNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	labUserPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

// validAgentCommand accepts only the panel's own Linux install one-liner.
func validAgentCommand(command string) bool {
	if command == "" {
		return true
	}
	if len(command) > 8192 || strings.ContainsAny(command, "\r\n\x00") {
		return false
	}
	return (strings.HasPrefix(command, "curl -fsSL ") || strings.HasPrefix(command, "printf '%s' ")) && strings.Contains(command, "/agent/linux/install.sh")
}

// The panel's address in the one-liner is the one this client reaches it by.
// When that is a tunnel on this computer's loopback, the guest reaches the
// same port at 10.0.2.2, QEMU's address for the host.
var labLoopbackURL = regexp.MustCompile(`://(127\.0\.0\.1|localhost|\[::1\])([:/'])`)

func guestAgentCommand(command string) string {
	return labLoopbackURL.ReplaceAllString(command, "://10.0.2.2$2")
}
func (l *Lab) validateCreate(request labCreateRequest, engine labEngine) (labImage, error) {
	minDisk := 0
	if request.Template != "" {
		template, err := l.template(request.Template)
		if err != nil {
			return labImage{}, err
		}
		request.ImageID, minDisk = template.ImageID, template.DiskGB
	}
	image, ok := labImageByID(request.ImageID)
	minDisk = max(minDisk, image.MinDisk)
	switch {
	case !labNamePattern.MatchString(request.Name):
		return image, errors.New("the name must start with a letter and use 2 to 31 lowercase letters, digits or -")
	case !ok:
		return image, errors.New("choose an image from the list")
	case request.CPUs < 1 || request.CPUs > engine.CPUs:
		return image, fmt.Errorf("CPUs must be between 1 and %d (this computer's logical processors)", engine.CPUs)
	case request.MemoryMB < 512 || (engine.MemoryMB > 0 && int64(request.MemoryMB) > engine.MemoryMB-1024):
		return image, fmt.Errorf("memory must be at least 512 MB and leave 1 GB to Windows (at most %d MB here)", engine.MemoryMB-1024)
	case request.DiskGB < minDisk || request.DiskGB > 2048:
		return image, fmt.Errorf("%s needs a disk of %d to 2048 GB", image.Name, minDisk)
	case !labUserPattern.MatchString(request.Username) || request.Username == "root":
		return image, errors.New("the user name must be a lowercase Linux user name other than root")
	case len(request.Password) > 128 || strings.ContainsAny(request.Password, "\r\n\x00"):
		return image, errors.New("the password must be one line of at most 128 characters")
	case request.Password != "" && len(request.Password) < 8:
		return image, errors.New("a password must have at least 8 characters")
	case !validAgentCommand(request.AgentCommand):
		return image, errors.New("the Agent install command is not the panel's own")
	case utf8.RuneCountInString(request.Group) > 40 || strings.ContainsAny(request.Group, "\r\n\t"):
		return image, errors.New("a group name is at most 40 characters on one line")
	case len(request.Script) > labScriptLimit || strings.ContainsRune(request.Script, 0) || !utf8.ValidString(request.Script):
		return image, fmt.Errorf("the first-boot script is at most %d KB of text", labScriptLimit>>10)
	}
	for _, vm := range l.machines() {
		if vm.Name == request.Name {
			return image, errors.New("a machine with this name already exists")
		}
	}
	// The disk grows as it is written; what must be free now is the base
	// image (when it still has to be downloaded) and some room to start.
	need := int64(2048)
	if _, err := os.Stat(l.imagePath(image)); err != nil && request.Template == "" {
		need += int64(image.SizeMB) * 2
	}
	if engine.DiskFree > 0 && engine.DiskFree < need {
		return image, fmt.Errorf("the disk holding the lab has %d MB free; at least %d MB are needed", engine.DiskFree, need)
	}
	return image, nil
}

func (l *Lab) create(request labCreateRequest, panel Panel) (*labJob, labVM, error) {
	engine := l.refreshEngine(false)
	if !engine.Found {
		return nil, labVM{}, errors.New("install QEMU first")
	}
	request.Name = strings.TrimSpace(request.Name)
	request.Username = strings.TrimSpace(request.Username)
	image, err := l.validateCreate(request, engine)
	if err != nil {
		return nil, labVM{}, err
	}
	mac := make([]byte, 3)
	_, _ = rand.Read(mac)
	vm := labVM{
		ID: shortID(), Name: request.Name, ImageID: image.ID, CPUs: request.CPUs, MemoryMB: request.MemoryMB, DiskGB: request.DiskGB,
		Username: request.Username, Password: request.Password != "", PasswordHash: hashIfSet(request.Password), Agent: request.AgentCommand != "", PanelID: panel.ID, PanelName: panel.Name,
		MAC: fmt.Sprintf("52:54:00:%02x:%02x:%02x", mac[0], mac[1], mac[2]), Autostart: request.Autostart, CreatedAt: time.Now(), Group: strings.TrimSpace(request.Group),
		Template: request.Template, Script: strings.TrimSpace(strings.ReplaceAll(request.Script, "\r\n", "\n")),
		Drill: request.drill,
	}
	base := l.imagePath(image)
	if vm.Template != "" {
		base = l.templateDisk(vm.Template)
	}
	if request.LabNetwork && request.labIP != "" {
		vm.LabIP = request.labIP
	} else if request.LabNetwork {
		if vm.LabIP, err = l.nextLabIP(""); err != nil {
			return nil, labVM{}, err
		}
	}
	job, err := l.startJob("create", vm.ID, "Preparing "+vm.Name, func(ctx context.Context, job *labJob) error {
		if vm.Template == "" {
			if err := l.ensureImage(ctx, image, job, 0.02, 0.8); err != nil {
				return err
			}
		}
		l.report(job, 0.82, "Creating the disk")
		if err := l.saveMachine(vm); err != nil {
			return err
		}
		fail := func(err error) error {
			os.RemoveAll(l.vmDir(vm.ID))
			return err
		}
		if err := createOverlay(ctx, engine.Path, base, filepath.Join(l.vmDir(vm.ID), "disk.qcow2"), vm.DiskGB); err != nil {
			return fail(err)
		}
		l.report(job, 0.9, "Writing first-boot settings")
		if err := l.writeSeed(vm, guestAgentCommand(request.AgentCommand)); err != nil {
			return fail(err)
		}
		if request.Start {
			l.report(job, 0.95, "Starting "+vm.Name)
			if err := l.boot(vm.ID); err != nil {
				return fmt.Errorf("the machine was created but did not start: %w", err)
			}
			if err := l.waitReady(ctx, job, vm.ID, request.AgentCommand != ""); err != nil {
				return fmt.Errorf("%s is running but not ready: %w", vm.Name, err)
			}
			if vm.Script != "" {
				l.report(job, 0.995, "Checking the first-boot script of "+vm.Name)
				if err := l.scriptResult(ctx, vm.ID); err != nil {
					return err
				}
			}
		}
		l.report(job, 1, vm.Name+" is ready")
		return nil
	})
	return job, vm, err
}
