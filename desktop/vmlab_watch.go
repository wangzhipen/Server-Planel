//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// While the client runs it looks after the machines that should be running:
//
//   - a machine whose QEMU ended with an error is started again, at most three
//     times in ten minutes, so a machine that cannot run does not loop;
//   - a machine the guest itself powered off (QEMU exits cleanly) is left off;
//   - when the client starts, machines that were running before Windows
//     restarted (or before they ended while the client was closed) come back;
//   - while any machine runs, Windows is asked not to sleep when idle;
//   - when Windows shuts down, machines are asked to shut down cleanly first,
//     and still count as running so they come back after the restart.

const (
	labWatchEvery      = 5 * time.Second
	labRestartWindow   = 10 * time.Minute
	labRestartsAllowed = 3
)

// Events the lab records on a machine; the page words them.
const (
	labEventRestored      = "restored"       // brought back when the client started
	labEventGuestShutdown = "guest-shutdown" // the system inside powered off
	labEventRestarted     = "restarted"      // QEMU failed and was started again
	labEventCrashLoop     = "crash-loop"     // failed too often; left off
	labEventStartFailed   = "start-failed"   // could not be started again
)

// claim marks a machine busy for a short action; false if it already is.
func (l *Lab) claim(id, what string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, busy := l.busy[id]; busy {
		return false
	}
	if _, moving := l.busy[labStorageTarget]; moving {
		return false
	}
	l.busy[id] = what
	return true
}

func (l *Lab) release(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.busy, id)
}

// updateMachine changes a machine's saved settings under the lab's lock, so
// the watchdog and a person's actions never overwrite each other.
func (l *Lab) updateMachine(id string, change func(*labVM)) error {
	l.vmMu.Lock()
	defer l.vmMu.Unlock()
	vm, err := l.machine(id)
	if err != nil {
		return err
	}
	change(&vm)
	return l.saveMachine(vm)
}

func (l *Lab) recordEvent(id, event, detail string, change func(*labVM)) {
	_ = l.updateMachine(id, func(vm *labVM) {
		vm.Event, vm.EventDetail, vm.EventAt = event, detail, time.Now()
		appendHistory(vm, labHistory{Kind: event, Detail: detail})
		if change != nil {
			change(vm)
		}
	})
	logf("vmlab: %s %s %s", id, event, detail)
}

// labWatchMutexName names the watchdog lock for one lab folder.
func labWatchMutexName(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	root = strings.ToLower(filepath.Clean(root))
	// The usual folder keeps the name older versions use, so an old and a new
	// client never both look after it while an update proves itself.
	if base := os.Getenv("LOCALAPPDATA"); base != "" && root == strings.ToLower(filepath.Join(base, "ServerPanel", "vmlab")) {
		return `Local\ServerPanelVMLabWatch`
	}
	sum := sha256.Sum256([]byte(root))
	return `Local\ServerPanelVMLabWatch-` + hex.EncodeToString(sum[:8])
}

type watchedProcess struct {
	pid    int
	handle windows.Handle
}

// watch runs for the life of the client.
func (l *Lab) watch() {
	defer func() {
		if failure := recover(); failure != nil {
			logf("vmlab: the watchdog stopped: %v", failure)
		}
	}()
	// SetThreadExecutionState and mutex ownership belong to the thread.
	runtime.LockOSThread()
	// One client looks after the machines: while an update proves itself the
	// old version runs beside the new one, and two watchdogs could start the
	// same machine twice. The mutex passes on when its owner ends.
	// The lock is per lab folder: a portable client with its own folder looks
	// after its own machines beside an installed client.
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(labWatchMutexName(l.root)))
	// An existing mutex comes back as a valid handle with
	// ERROR_ALREADY_EXISTS: another client (the old one during an update)
	// still has it open, so wait for it below. Giving up here left the
	// machines without watchdog, usage or autostart (B9-04).
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) && mutex != 0 {
		err = nil
	}
	if err != nil {
		logf("vmlab: watchdog lock: %v", err)
		return
	}
	// Running machines need the lab network even before this client holds
	// the lock; the switch's port is shared, so only one client gets it.
	for _, vm := range l.machines() {
		if vm.LabIP != "" {
			l.ensureSwitch()
			break
		}
	}
	for {
		event, _ := windows.WaitForSingleObject(mutex, 0)
		if event == windows.WAIT_OBJECT_0 || event == windows.WAIT_ABANDONED {
			break
		}
		time.Sleep(labWatchEvery)
	}
	l.watching.Store(true)
	l.cleanBuilds()
	l.expireTrash(time.Now())
	go l.sampleLoop()
	for _, vm := range l.machines() {
		if vm.LabIP != "" {
			l.ensureSwitch()
			break
		}
	}
	go l.autostartMachines(windowsBoot())
	handles := map[string]watchedProcess{}
	awake := false
	var autoChecked, pressureChecked time.Time
	trashChecked := time.Now()
	var pressure labPressure
	for {
		running := l.watchOnce(handles)
		if time.Since(pressureChecked) >= time.Minute && !l.ending.Load() {
			pressureChecked = time.Now()
			l.checkPressure(&pressure, pressureChecked)
		}
		if time.Since(trashChecked) > time.Hour && !l.ending.Load() {
			trashChecked = time.Now()
			l.expireTrash(trashChecked)
		}
		if running && time.Since(autoChecked) > time.Hour && !l.ending.Load() {
			autoChecked = time.Now()
			l.autoSnapshots(autoChecked)
		}
		if running != awake {
			awake = running
			keepSystemAwake(awake)
		}
		time.Sleep(labWatchEvery)
	}
}

// watchOnce checks every machine once and says whether any is running.
func (l *Lab) watchOnce(handles map[string]watchedProcess) bool {
	if l.ending.Load() || l.isBusy(labStorageTarget) {
		return l.anyRunning()
	}
	if _, err := os.Stat(filepath.Join(l.storage(), "vms")); err != nil {
		return false
	}
	anyRunning := false
	seen := map[string]bool{}
	for _, vm := range l.machines() {
		seen[vm.ID] = true
		alive := l.running(vm)
		if alive {
			anyRunning = true
			l.noticeDiskError(vm)
			l.heartbeat(vm)
			if watched, ok := handles[vm.ID]; !ok || watched.pid != vm.PID {
				if ok {
					windows.CloseHandle(watched.handle)
				}
				if handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(vm.PID)); err == nil {
					handles[vm.ID] = watchedProcess{pid: vm.PID, handle: handle}
				}
			}
			continue
		}
		watched, known := handles[vm.ID]
		exitCode := uint32(0)
		if known {
			_ = windows.GetExitCodeProcess(watched.handle, &exitCode)
			windows.CloseHandle(watched.handle)
			delete(handles, vm.ID)
		}
		if vm.Want != "running" || l.isBusy(vm.ID) {
			continue
		}
		if current, err := l.machine(vm.ID); err != nil || current.PID != vm.PID {
			continue // restarted by the lab since it was read
		}
		switch {
		case !known || watched.pid != vm.PID:
			// Not seen running by this client: Windows restarted, or it ended
			// while the client was closed.
			l.bringBack(vm, labEventRestored, "")
		case exitCode == 0 && guestRestarted(filepath.Join(l.vmDir(vm.ID), "serial.log")):
			// The system inside restarted; QEMU ends on a restart (see reboot).
			l.bringBack(vm, "", "")
		case exitCode == 0:
			l.recordEvent(vm.ID, labEventGuestShutdown, "", func(vm *labVM) { vm.Want = "stopped" })
		default:
			detail := fmt.Sprintf("QEMU exit code %#x", exitCode)
			if tail := logTail(filepath.Join(l.vmDir(vm.ID), "qemu.log"), 300); tail != "" {
				detail += ": " + tail
			}
			var recent []time.Time
			for _, at := range vm.Restarts {
				if time.Since(at) < labRestartWindow {
					recent = append(recent, at)
				}
			}
			if len(recent) >= labRestartsAllowed {
				l.recordEvent(vm.ID, labEventCrashLoop, detail, func(vm *labVM) { vm.Want = "stopped"; vm.Restarts = nil })
				continue
			}
			_ = l.updateMachine(vm.ID, func(vm *labVM) { vm.Restarts = append(recent, time.Now()) })
			l.bringBack(vm, labEventRestarted, detail)
		}
		if vm, err := l.machine(vm.ID); err == nil && l.running(vm) {
			anyRunning = true
		}
	}
	for id, watched := range handles {
		if !seen[id] {
			windows.CloseHandle(watched.handle)
			delete(handles, id)
		}
	}
	return anyRunning
}

// bringBack starts a machine on its own; if it cannot, it is left off with
// the reason, rather than tried again every few seconds.
func (l *Lab) bringBack(vm labVM, event, detail string) {
	if err := l.start(vm.ID); err != nil {
		if strings.Contains(err.Error(), "busy") || strings.Contains(err.Error(), "moving") {
			return
		}
		l.recordEvent(vm.ID, labEventStartFailed, err.Error(), func(vm *labVM) { vm.Want = "stopped" })
		return
	}
	if event != "" {
		l.recordEvent(vm.ID, event, detail, nil)
	}
}

// guestRestarted tells a restart from inside the machine from a power-off,
// both of which end QEMU cleanly: Linux's last words on the serial console
// since it last booted say which.
func guestRestarted(serialLog string) bool {
	text := logTail(serialLog, 64<<10)
	if boot := strings.LastIndex(text, "Linux version"); boot >= 0 {
		text = text[boot:]
	}
	restart := strings.LastIndex(text, "reboot: Restarting system")
	return restart >= 0 && restart > strings.LastIndex(text, "reboot: Power down")
}

func (l *Lab) anyRunning() bool {
	for _, vm := range l.machines() {
		if l.running(vm) {
			return true
		}
	}
	return false
}

func logTail(path string, limit int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if len(text) > limit {
		text = text[len(text)-limit:]
	}
	return text
}

var procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

// keepSystemAwake asks Windows not to sleep when idle while machines run. A
// closed lid or the Start menu's Sleep still sleeps; that is the person's call.
func keepSystemAwake(on bool) {
	flags := uintptr(esContinuous)
	if on {
		flags |= esSystemRequired
	}
	procSetThreadExecutionState.Call(flags)
}

var (
	procShutdownBlockReasonCreate  = user32.NewProc("ShutdownBlockReasonCreate")
	procShutdownBlockReasonDestroy = user32.NewProc("ShutdownBlockReasonDestroy")
)

// windowsEnding is told Windows is about to end the session: if machines
// run, it says why the client needs a moment.
func (l *Lab) windowsEnding(hwnd uintptr) {
	if !l.anyRunning() {
		return
	}
	reason, _ := windows.UTF16PtrFromString("正在关闭虚拟机 / Shutting down virtual machines")
	procShutdownBlockReasonCreate.Call(hwnd, uintptr(unsafe.Pointer(reason)))
}

// windowsStayed is told a shutdown was cancelled: the lab goes on as before.
func (l *Lab) windowsStayed(hwnd uintptr) {
	l.ending.Store(false)
	procShutdownBlockReasonDestroy.Call(hwnd)
}

// shutDownForWindows asks every running machine to shut down cleanly and
// waits for them a short while. The machines still want to run, so they
// come back when the client starts after Windows does.
func (l *Lab) shutDownForWindows(hwnd uintptr, wait time.Duration) {
	l.ending.Store(true)
	defer procShutdownBlockReasonDestroy.Call(hwnd)
	var running []labVM
	for _, vm := range l.machines() {
		if l.running(vm) {
			running = append(running, vm)
			if err := askShutdown(vm); err != nil {
				logf("vmlab: %s did not take the shutdown request: %v", vm.Name, err)
			}
		}
	}
	if len(running) == 0 {
		return
	}
	logf("vmlab: shutting down %d machines for Windows", len(running))
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		left := 0
		for _, vm := range running {
			if l.running(vm) {
				left++
			}
		}
		if left == 0 {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	// Whatever is still running is ended now, so its disk is closed by QEMU
	// rather than torn away by Windows.
	for _, vm := range running {
		if l.running(vm) {
			_, _ = qmp(vm.QMPPort, "quit", nil)
		}
	}
}

const labEventDiskFull = "disk-full" // paused because its disk could not be written

const labEventForwardSkipped = "forward-skipped" // started without forwards whose ports were taken

const labEventAccelFallback = "accel-fallback" // hardware acceleration refused it; started without

// noticeDiskError records, once, that QEMU paused a machine because writing
// its disk failed (nearly always a full drive). Resume works once there is room.
func (l *Lab) noticeDiskError(vm labVM) {
	answer, err := qmp(vm.QMPPort, "query-status", nil)
	if err != nil {
		return
	}
	var state struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(answer, &state) != nil || state.Status != "io-error" || (vm.Event == labEventDiskFull && vm.EventAt.After(vm.StartedAt)) {
		return
	}
	free := diskFreeMB(filepath.VolumeName(l.vmDir(vm.ID)) + `\`)
	l.recordEvent(vm.ID, labEventDiskFull, fmt.Sprintf("%d MB free on %s", free, filepath.VolumeName(l.vmDir(vm.ID))), nil)
}

// rotateLabLog keeps one older copy of a log that has grown past limit. QEMU
// holds the file while it runs, so this is done before each start.
func rotateLabLog(path string, limit int64) {
	if info, err := os.Stat(path); err == nil && info.Size() > limit {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
}

// machineLog is the end of a machine's serial console log (what it printed
// while booting and running) or of QEMU's own log.
func (l *Lab) machineLog(id, kind string) (string, error) {
	if _, err := l.machine(id); err != nil {
		return "", err
	}
	if kind == "script" {
		return l.scriptLog(id)
	}
	name := "serial.log"
	if kind == "qemu" {
		name = "qemu.log"
	}
	file, err := os.Open(filepath.Join(l.vmDir(id), name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	const limit = 256 << 10
	if info, err := file.Stat(); err == nil && info.Size() > limit {
		_, _ = file.Seek(info.Size()-limit, 0)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit))
	return string(data), err
}
