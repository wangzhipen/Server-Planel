//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A download the server has started sending but then stops feeding ends here.
// Preparing a file before the first byte has no such limit: it can take minutes.
const downloadStallLimit = 2 * time.Minute

type download struct {
	panelID string
	id      string
	window  *Window
	name    string
	dest    string
	cancel  context.CancelFunc
	stage   string // queued, preparing on the panel, then receiving here
	done    int64
	total   int64
	// What it fetches, kept so a failed download can be tried again.
	hostID string
	remote string
	size   int64
	start  func() // set while it waits for a free slot
}

const defaultDownloadConcurrency = 3

// downloadLimit shares a speed limit between every download of this program.
var downloadLimit = &rateLimiter{}

type rateLimiter struct {
	mu        sync.Mutex
	perSecond int64 // bytes; 0 is no limit
	allowance float64
	last      time.Time
}

func (l *rateLimiter) set(perSecond int64) {
	l.mu.Lock()
	l.perSecond, l.allowance, l.last = perSecond, 0, time.Time{}
	l.mu.Unlock()
}

// wait holds a reader back until n more bytes fit under the limit.
func (l *rateLimiter) wait(ctx context.Context, n int) error {
	l.mu.Lock()
	rate := l.perSecond
	if rate <= 0 {
		l.mu.Unlock()
		return nil
	}
	now := time.Now()
	if l.last.IsZero() {
		l.last = now
	}
	l.allowance += now.Sub(l.last).Seconds() * float64(rate)
	if l.allowance > float64(rate) {
		l.allowance = float64(rate)
	}
	l.last = now
	l.allowance -= float64(n)
	var delay time.Duration
	if l.allowance < 0 {
		delay = time.Duration(-l.allowance / float64(rate) * float64(time.Second))
	}
	l.mu.Unlock()
	if delay <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

// downloadError is what went wrong, in words the person can act on.
type downloadError struct{ zh, en string }

func (e *downloadError) Error() string { return e.en }

func statusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return &downloadError{"登录已过期，请重新登录后再下载", "Your login has expired. Sign in again and retry."}
	case http.StatusForbidden:
		return &downloadError{"没有下载这个文件的权限", "You do not have access to this file."}
	case http.StatusTooManyRequests:
		return &downloadError{"面板正在处理其他下载，请等它们完成后重试", "The panel is busy with other downloads. Retry when they finish."}
	case http.StatusInsufficientStorage:
		return &downloadError{"面板服务器的暂存空间不足", "The panel server is short of staging space."}
	case http.StatusNotFound:
		return &downloadError{"这次下载已失效（面板可能重启过），请重新下载", "This download is gone; the panel may have restarted. Download again."}
	}
	return &downloadError{fmt.Sprintf("面板没能准备这个文件（HTTP %d），请检查主机连接和路径", status), fmt.Sprintf("The panel could not prepare this file (HTTP %d). Check the host connection and path.", status)}
}

// cleanFileName makes a name from a server safe to offer as a Windows file name.
func cleanFileName(name string) string {
	clean := strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	clean = strings.TrimRight(strings.TrimSpace(clean), ". ")
	base := strings.ToUpper(strings.SplitN(clean, ".", 2)[0])
	switch base {
	case "", "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return "download" + strings.TrimLeft(clean, "._")
	}
	return clean
}

// fetchToFile saves a response beside dest and moves it into place only once all
// of it has arrived and matches what the server says it sent. Nothing partial is
// ever left under the chosen name, and a file already there survives a failure.
// How many times a download that broke off picks up where it stopped.
const resumeAttempts = 5

var resumePause = 2 * time.Second

func fetchToFile(ctx context.Context, client *http.Client, request *http.Request, dest string, stall time.Duration, progress func(done, total int64)) (err error) {
	file, err := os.CreateTemp(filepath.Dir(dest), ".panel-download-*.part")
	if err != nil {
		return err
	}
	part := file.Name()
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(part)
		}
	}()
	digest := sha256.New()
	var done, total int64 = 0, -1
	var tag, checksum string
	for attempt := 0; ; attempt++ {
		var finished bool
		finished, err = fetchRange(ctx, client, request, file, digest, &done, &total, &tag, &checksum, stall, progress)
		if finished {
			break
		}
		// A connection that broke after some of the file arrived goes on from
		// there; nothing that arrived is fetched twice.
		var known *downloadError
		resumable := err != nil && ctx.Err() == nil && done > 0 && tag != "" && attempt < resumeAttempts && !errors.As(err, &known)
		if !resumable {
			if err == nil {
				err = &downloadError{"连接中断：文件没有收全", "The connection broke before the whole file arrived."}
			}
			return err
		}
		logf("download resumes at %d bytes: %v", done, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(resumePause):
		}
	}
	if total >= 0 && done != total {
		return &downloadError{"连接中断：文件没有收全", "The connection broke before the whole file arrived."}
	}
	if checksum != "" && !strings.EqualFold(checksum, hex.EncodeToString(digest.Sum(nil))) {
		return &downloadError{"文件校验不一致，已丢弃，请重试", "The file failed its checksum and was discarded. Retry."}
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(part, dest)
}

// fetchRange receives the file from byte done on, appending to file. It
// reports finished once the body ended where the file does.
func fetchRange(ctx context.Context, client *http.Client, request *http.Request, file *os.File, digest io.Writer, done, total *int64, tag, checksum *string, stall time.Duration, progress func(done, total int64)) (bool, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	attempt := request.Clone(ctx)
	if *done > 0 {
		attempt.Header.Set("Range", "bytes="+strconv.FormatInt(*done, 10)+"-")
		attempt.Header.Set("If-Range", *tag)
	}
	response, err := client.Do(attempt)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	switch {
	case *done == 0 && response.StatusCode == http.StatusOK:
		*total = response.ContentLength
		*tag = response.Header.Get("ETag")
		*checksum = response.Header.Get("X-Content-SHA256")
	case *done > 0 && response.StatusCode == http.StatusPartialContent:
		expectedPrefix := "bytes " + strconv.FormatInt(*done, 10) + "-"
		if !strings.HasPrefix(strings.TrimSpace(response.Header.Get("Content-Range")), expectedPrefix) {
			return false, &downloadError{"服务器返回的分段范围不一致，请重新下载", "The server returned an unexpected byte range. Download the file again."}
		}
	case *done > 0 && response.StatusCode == http.StatusOK:
		// The file changed under the same name: start it over.
		return false, &downloadError{"服务器上的文件在下载中途变了，请重新下载", "The file changed on the server during the download. Download it again."}
	default:
		return false, statusError(response.StatusCode)
	}
	stalled := &downloadError{"连接中断：长时间没有收到数据", "The connection stalled: no data for a long time."}
	watchdog := time.AfterFunc(stall, func() { cancel(stalled) })
	defer watchdog.Stop()
	buffer := make([]byte, 256<<10)
	progress(*done, *total)
	for {
		count, readErr := response.Body.Read(buffer)
		if count > 0 {
			watchdog.Reset(stall)
			if _, err := file.Write(buffer[:count]); err != nil {
				return false, err
			}
			digest.Write(buffer[:count])
			*done += int64(count)
			progress(*done, *total)
			if err := downloadLimit.wait(ctx, count); err != nil {
				return false, err
			}
		}
		if readErr == io.EOF {
			return *total < 0 || *done == *total, nil
		}
		if readErr != nil {
			if cause := context.Cause(ctx); cause != nil {
				var known *downloadError
				if errors.As(cause, &known) && *done > 0 {
					// A stall is worth picking up again like any broken connection.
					return false, readErr
				}
				return false, cause
			}
			return false, readErr
		}
	}
}

func (a *App) describeDownloadError(err error) string {
	var known *downloadError
	switch {
	case errors.As(err, &known):
		return a.t(known.zh, known.en)
	case errors.Is(err, windows.ERROR_DISK_FULL), errors.Is(err, windows.ERROR_HANDLE_DISK_FULL):
		return a.t("这台电脑的磁盘空间不足", "This computer is out of disk space.")
	case errors.Is(err, os.ErrPermission), errors.Is(err, windows.ERROR_SHARING_VIOLATION):
		return a.t("不能写入这个位置，或文件正被其他程序占用", "Cannot write there, or another program has the file open.")
	}
	return a.t("连接中断，请确认面板可用后重试", "The connection broke. Check the panel and retry.")
}

func (a *App) emitDownload(d *download, state, message string) {
	if a.windows[d.window.hwnd] != d.window {
		return
	}
	d.window.emit(map[string]any{"t": "saveFile", "id": d.id, "state": state, "name": d.name, "stage": d.stage, "bytes": d.done, "total": d.total, "error": message, "dest": d.dest, "host": d.hostID, "path": d.remote})
}

// saveFile asks where to save (or saves into a folder shared with the local
// pane), then has the panel prepare the file and fetches it through this
// panel's gateway. A failed download, named by retry, goes to where it went.
func (a *App) saveFile(w *Window, id, hostID, remote, name string, size int64, root, dir, retry string) {
	refuse := func(message string) {
		w.emit(map[string]any{"t": "saveFile", "id": id, "state": "failed", "name": name, "error": message})
	}
	if id == "" || hostID == "" || remote == "" || w.panel == nil || a.downloads[id] != nil {
		refuse(a.t("这个下载请求不被接受", "This download request is not accepted."))
		return
	}
	var dest string
	if earlier, ok := a.retryable[retry]; ok && earlier.window == w && earlier.hostID == hostID && earlier.remote == remote {
		dest = earlier.dest
		delete(a.retryable, retry)
	} else if root != "" {
		var err error
		if dest, err = saveDestination(root, dir, name); err != nil {
			refuse(a.t("不能保存到这个文件夹：", "Cannot save into this folder: ") + err.Error())
			return
		}
	} else {
		chosen := false
		if dest, chosen = a.askSavePath(w, cleanFileName(name)); !chosen {
			w.emit(map[string]any{"t": "saveFile", "id": id, "state": "dismissed", "name": name})
			return
		}
		a.config.SaveDir = filepath.Dir(dest)
		a.config.save()
	}
	for _, active := range a.downloads {
		if strings.EqualFold(filepath.Clean(active.dest), filepath.Clean(dest)) {
			refuse(a.t("这个位置已有下载正在进行，请等待完成或选择其他文件名", "A download to this location is already running. Wait or choose another name."))
			return
		}
	}
	if size <= 0 {
		size = -1
	}
	d := &download{id: id, window: w, panelID: w.panelID, name: filepath.Base(dest), dest: dest, stage: "queued", total: size, hostID: hostID, remote: remote, size: size}
	d.start = func() { a.runDownload(d) }
	a.downloads[id] = d
	a.emitDownload(d, "queued", "")
	a.startQueuedDownloads()
}

func (a *App) downloadConcurrency() int {
	if n := a.config.DownloadConcurrency; n >= 1 && n <= 10 {
		return n
	}
	return defaultDownloadConcurrency
}

// startQueuedDownloads starts waiting downloads, oldest first, while slots are free.
func (a *App) startQueuedDownloads() {
	running := 0
	var waiting []*download
	for _, d := range a.downloads {
		if d.start == nil {
			running++
		} else {
			waiting = append(waiting, d)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].id < waiting[j].id })
	for _, d := range waiting {
		if running >= a.downloadConcurrency() {
			return
		}
		start := d.start
		d.start = nil
		running++
		start()
	}
}

func (a *App) runDownload(d *download) {
	w := d.window
	if a.windows[w.hwnd] != w || w.panel == nil {
		a.finishDownload(d, &downloadError{"发起下载的窗口已关闭", "The window that started this download has closed."}, false)
		return
	}
	gateway, err := a.gatewayFor(w.panel)
	if err != nil {
		logf("download gateway: %v", err)
		a.finishDownload(d, err, false)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.stage = "preparing"
	hostID, remote, dest, size := d.hostID, d.remote, d.dest, d.size
	a.emitDownload(d, "preparing", "")
	a.showTaskbarProgress(w)
	source := &ticketSource{
		base:     gateway.origin + "/api/v8/hosts/" + url.PathEscape(hostID) + "/files/download/tickets",
		cookie:   &http.Cookie{Name: gateway.cookieName, Value: gateway.secret},
		client:   &http.Client{Transport: &http.Transport{DisableCompression: true}},
		pause:    1500 * time.Millisecond,
		patience: 90 * time.Second,
	}
	go func() {
		defer source.client.CloseIdleConnections()
		report := func(stage string) func(done, total int64) {
			last := time.Time{}
			return func(done, total int64) {
				if now := time.Now(); done != total && now.Sub(last) < 200*time.Millisecond {
					return
				} else {
					last = now
				}
				if total <= 0 {
					total = size
				}
				ui(func() {
					d.stage, d.done, d.total = stage, done, total
					a.emitDownload(d, stage, "")
					a.showTaskbarProgress(w)
				})
			}
		}
		err := source.save(ctx, remote, dest, report("preparing"), report("receiving"))
		cancelled := ctx.Err() != nil && errors.Is(err, context.Canceled)
		cancel()
		ui(func() { a.finishDownload(d, err, cancelled) })
	}()
}

// ticketSource is one panel's two-step download: prepare, then fetch.
type ticketSource struct {
	base     string
	cookie   *http.Cookie
	client   *http.Client
	pause    time.Duration
	patience time.Duration // how long the panel may stay unreachable, as in a restart
}

func (s *ticketSource) call(ctx context.Context, method, target string, body any, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, err
	}
	request.AddCookie(s.cookie)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := s.client.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusOK && out != nil {
		return response.StatusCode, json.NewDecoder(response.Body).Decode(out)
	}
	return response.StatusCode, nil
}

// waitReady watches a ticket until the file is on the panel.
func (s *ticketSource) waitReady(ctx context.Context, target string, progress func(done, total int64)) error {
	lastAnswer := time.Now()
	for {
		var answer struct {
			State    string `json:"state"`
			Received int64  `json:"received"`
			Size     int64  `json:"size"`
			Status   int    `json:"status"`
		}
		status, err := s.call(ctx, http.MethodGet, target, nil, &answer)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil || status == http.StatusBadGateway || status == http.StatusServiceUnavailable:
			if time.Since(lastAnswer) > s.patience {
				if err == nil {
					err = statusError(status)
				}
				return err
			}
		case status != http.StatusOK:
			return statusError(status)
		case answer.State == "ready":
			return nil
		case answer.State == "failed":
			return statusError(answer.Status)
		default:
			lastAnswer = time.Now()
			progress(answer.Received, 0)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.pause):
		}
	}
}

func (s *ticketSource) save(ctx context.Context, remote, dest string, preparing, receiving func(done, total int64)) error {
	var created struct {
		Ticket string `json:"ticket"`
	}
	status, err := s.call(ctx, http.MethodPost, s.base, map[string]string{"path": remote}, &created)
	if err != nil {
		return err
	}
	if status != http.StatusOK || created.Ticket == "" {
		return statusError(status)
	}
	target := s.base + "/" + url.PathEscape(created.Ticket)
	// Cancelled or finished alike, the panel's copy is no longer needed.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.call(cleanup, http.MethodDelete, target, nil, nil)
	}()
	if err = s.waitReady(ctx, target, preparing); err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodGet, target+"/content", nil)
	if err != nil {
		return err
	}
	request.AddCookie(s.cookie)
	return fetchToFile(ctx, s.client, request, dest, downloadStallLimit, receiving)
}

func (a *App) finishDownload(d *download, err error, cancelled bool) {
	delete(a.downloads, d.id)
	defer a.startQueuedDownloads()
	if a.updater != nil {
		defer a.updater.resumeAfterDownloads(len(a.downloads))
	}
	if err != nil && !cancelled {
		if len(a.retryable) >= 64 {
			for id := range a.retryable {
				delete(a.retryable, id)
				break
			}
		}
		a.retryable[d.id] = d
	}
	window := d.window
	foreground, _, _ := procGetForegroundWindow.Call()
	_, watching := a.windows[foreground]
	switch {
	case cancelled:
		logf("download cancelled: %s", d.name)
		a.emitDownload(d, "cancelled", "")
	case err != nil:
		logf("download failed: %s: %v", d.name, err)
		message := a.describeDownloadError(err)
		a.emitDownload(d, "failed", message)
		if !watching {
			a.notify(a.notifyWindow(window), a.t("下载失败：", "Download failed: ")+d.name, message, "error", "", "")
		}
	default:
		logf("download saved: %s", d.name)
		a.finished[d.id] = d.dest
		if window != nil {
			if window.clipboardDownloads == nil {
				window.clipboardDownloads = map[string]clipboardDownload{}
			}
			if len(window.clipboardDownloads) >= 128 {
				for id := range window.clipboardDownloads {
					delete(window.clipboardDownloads, id)
					break
				}
			}
			window.clipboardDownloads[d.id] = clipboardDownload{path: d.dest, panelID: d.panelID}
		}
		a.emitDownload(d, "done", "")
		if !watching {
			a.notify(a.notifyWindow(window), a.t("下载完成：", "Download finished: ")+d.name, d.dest, "info", "", "")
		}
	}
	a.showTaskbarProgress(window)
}

// notifyWindow is the window that started something, or the main one if it has closed.
func (a *App) notifyWindow(w *Window) *Window {
	if a.windows[w.hwnd] == w {
		return w
	}
	return a.primary()
}

func (a *App) cancelDownload(id string) {
	d := a.downloads[id]
	switch {
	case d == nil:
	case d.start != nil:
		// Still waiting for a slot: nothing to stop.
		d.start = nil
		a.finishDownload(d, nil, true)
	case d.cancel != nil:
		d.cancel()
	}
}

// revealDownload shows a saved file in Explorer. Only a file this program saved
// can be named, by its id: the page cannot point Explorer anywhere else.
func (a *App) revealDownload(id string) {
	dest, ok := a.finished[id]
	if !ok {
		return
	}
	if _, err := os.Stat(dest); err != nil {
		shellOpen(filepath.Dir(dest))
		return
	}
	revealFile(dest)
}

func revealFile(path string) {
	procShellExecuteW.Call(0, up("open"), up("explorer.exe"), up(`/select,"`+path+`"`), 0, swShowNormal)
}

type openFileName struct {
	StructSize    uint32
	Owner         uintptr
	Instance      uintptr
	Filter        *uint16
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32
	File          *uint16
	MaxFile       uint32
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExtension uint16
	DefExt        *uint16
	CustData      uintptr
	Hook          uintptr
	TemplateName  *uint16
	Reserved      uintptr
	Reserved2     uint32
	FlagsEx       uint32
}

const (
	ofnOverwritePrompt = 0x00000002
	ofnHideReadOnly    = 0x00000004
	ofnNoChangeDir     = 0x00000008
	ofnPathMustExist   = 0x00000800
	ofnExplorer        = 0x00080000
)

// askSavePath runs the system's save dialog, which also asks before overwriting.
func (a *App) askSavePath(w *Window, name string) (string, bool) {
	buffer := make([]uint16, 32768)
	suggested, err := windows.UTF16FromString(name)
	if err != nil || len(suggested) > len(buffer) {
		suggested = []uint16{0}
	}
	copy(buffer, suggested)
	filter := utf16.Encode([]rune(a.t("所有文件", "All files") + "\x00*.*\x00\x00"))
	dialog := openFileName{
		Owner:   w.hwnd,
		Filter:  &filter[0],
		File:    &buffer[0],
		MaxFile: uint32(len(buffer)),
		Flags:   ofnOverwritePrompt | ofnHideReadOnly | ofnNoChangeDir | ofnPathMustExist | ofnExplorer,
	}
	dialog.StructSize = uint32(unsafe.Sizeof(dialog))
	if a.config.SaveDir != "" {
		dialog.InitialDir, _ = windows.UTF16PtrFromString(a.config.SaveDir)
	}
	saved, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&dialog)))
	if saved == 0 {
		return "", false
	}
	return windows.UTF16ToString(buffer), true
}

// ITaskbarList3, called only on the UI thread.
var (
	taskbarClass = windows.GUID{Data1: 0x56FDF344, Data2: 0xFD6D, Data3: 0x11D0, Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	taskbarIface = windows.GUID{Data1: 0xEA1AFB91, Data2: 0x9E28, Data3: 0x4B86, Data4: [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
	taskbarList  uintptr
	taskbarTried bool
)

const (
	tbpfNoProgress    = 0
	tbpfIndeterminate = 1
	tbpfNormal        = 2

	taskbarHrInit           = 3
	taskbarSetProgressValue = 9
	taskbarSetProgressState = 10
)

func taskbarCall(method int, args ...uintptr) {
	table := *(*uintptr)(unsafe.Pointer(taskbarList))
	function := *(*uintptr)(unsafe.Pointer(table + uintptr(method)*unsafe.Sizeof(uintptr(0))))
	syscall.SyscallN(function, append([]uintptr{taskbarList}, args...)...)
}

func loadTaskbar() bool {
	if !taskbarTried {
		taskbarTried = true
		const clsctxInprocServer = 1
		result, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&taskbarClass)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(&taskbarIface)), uintptr(unsafe.Pointer(&taskbarList)))
		if int32(result) < 0 || taskbarList == 0 {
			logf("taskbar progress unavailable: 0x%x", uint32(result))
			taskbarList = 0
		} else {
			taskbarCall(taskbarHrInit)
		}
	}
	return taskbarList != 0
}

// taskbarSummary adds up what a window is transferring. A download counts half
// for reaching the panel and half for reaching this computer.
func taskbarSummary(downloads []*download, upload float64) (state int, done, total uint64) {
	const scale = 1 << 20
	anyUnknown := false
	for _, d := range downloads {
		if d.total <= 0 {
			anyUnknown = true
			continue
		}
		share := min(float64(d.done)/float64(d.total), 1) / 2
		if d.stage == "receiving" {
			share += 0.5
		}
		done += uint64(share * scale)
		total += scale
	}
	if upload >= 0 {
		done += uint64(upload * scale)
		total += scale
	}
	switch {
	case total > 0:
		return tbpfNormal, done, total
	case anyUnknown:
		return tbpfIndeterminate, 0, 0
	}
	return tbpfNoProgress, 0, 0
}

func (a *App) showTaskbarProgress(w *Window) {
	if a.windows[w.hwnd] != w || !loadTaskbar() {
		return
	}
	var mine []*download
	for _, d := range a.downloads {
		if d.window == w {
			mine = append(mine, d)
		}
	}
	upload := -1.0
	if w.upload != nil {
		upload = *w.upload
	}
	state, done, total := taskbarSummary(mine, upload)
	taskbarCall(taskbarSetProgressState, w.hwnd, uintptr(state))
	if state == tbpfNormal {
		taskbarCall(taskbarSetProgressValue, w.hwnd, uintptr(done), uintptr(total))
	}
}
