package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Workspaces on this computer (DA1, docs/ai-desktop-agent-design-2026-11.md
// §3). The person picks, in the system's folder dialog, the folders the
// assistant may work in; the panel's workspace tools then run here through
// the assistant's channel (clientexec.go). The tools are the same POSIX
// scripts the panel runs on Linux hosts, run by Git for Windows' bash in the
// folder; whole files are written natively. Every operation checks that its
// folder is one the person granted, links resolved, and nothing runs
// elevated: it is this person's own account.

const (
	maxAIRoots = 32
	// wsOutputLimit is the most a script returns (the panel clips further).
	wsOutputLimit = 8 << 20
	wsPutLimit    = 32 << 20
	wsMaxSeconds  = 30 * 60
)

var (
	errAIRoot       = errors.New("这个文件夹还没有交给 AI 使用：请用户点 AI 输入框下方的「工作目录」按钮选择这个文件夹（选过的文件夹才能打开），客户端没有其他授权入口 / this folder is not one you let the assistant work in: pick it with the Working folder button under the AI composer")
	errNoGitBash    = errors.New("这一步要用 Git for Windows（Git 面板、运行命令和 AI 的部分代码工具靠它的 bash）；浏览、编辑、保存、搜索文件和终端不需要。需要时从 git-scm.com 安装后重试 / this step needs Git for Windows (git, run commands and some assistant tools use its bash); browsing, editing, saving, searching and terminals do not")
	errAIRootGone   = errors.New("这个文件夹在电脑上已经不存在了（可能被删除、改名或移走了）/ the folder no longer exists on this computer")
	errAIRootRefuse = errors.New("pick a project folder, not a drive, the Windows or Program Files folder, your whole user folder or the client's own folder")
	msysPathPattern = regexp.MustCompile(`^/([a-zA-Z])(/.*)?$`)
)

var aiRoots struct {
	mu    sync.RWMutex
	roots []LocalRoot
}

func setAIRoots(roots []LocalRoot) {
	aiRoots.mu.Lock()
	aiRoots.roots = append([]LocalRoot(nil), roots...)
	aiRoots.mu.Unlock()
}

func listAIRoots() []LocalRoot {
	aiRoots.mu.RLock()
	defer aiRoots.mu.RUnlock()
	return append([]LocalRoot{}, aiRoots.roots...) // never null in JSON
}

func init() {
	clientOps["ws.sh"] = opWorkspaceScript
	clientOps["ws.put"] = opWorkspacePut
	clientOps["ws.roots"] = func(context.Context, *Gateway, json.RawMessage) (any, error) {
		return map[string]any{"roots": listAIRoots(), "bash": gitBash() != "", "native": true}, nil
	}
}

// refusedAIRoot: folders that are never a workspace.
func refusedAIRoot(path string) bool {
	clean := strings.TrimRight(filepath.Clean(path), `\`)
	if len(clean) <= 3 || filepath.VolumeName(clean) == clean {
		return true
	}
	if strings.HasPrefix(clean, `\\`) {
		return true // network shares
	}
	same := func(other string) bool { return other != "" && strings.EqualFold(clean, filepath.Clean(other)) }
	under := func(other string) bool { return other != "" && within(filepath.Clean(other), clean) }
	home, _ := os.UserHomeDir()
	if same(home) || same(filepath.Join(home, "Desktop")) || same(filepath.Join(home, "Documents")) || same(filepath.Join(home, "Downloads")) {
		return true
	}
	for _, system := range []string{os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData"), dataDir()} {
		if same(system) || under(system) {
			return true
		}
	}
	if same(filepath.Join(home, "AppData")) || under(filepath.Join(home, "AppData")) || same(filepath.Join(home, ".ssh")) || under(filepath.Join(home, ".ssh")) {
		return true
	}
	return false
}

// aiRootFor is the granted folder that holds path (path itself or above
// it), links resolved on both sides.
func aiRootFor(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) {
		return "", errAIRoot
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(path))
	if errors.Is(err, os.ErrNotExist) {
		return "", errAIRootGone
	}
	if err != nil {
		return "", fmt.Errorf("the folder cannot be opened: %w", err)
	}
	for _, root := range listAIRoots() {
		granted, err := filepath.EvalSymlinks(root.Path)
		if err != nil {
			continue
		}
		if strings.EqualFold(granted, real) || within(granted, real) {
			if refusedAIRoot(real) {
				return "", errAIRootRefuse
			}
			return real, nil
		}
	}
	return "", errAIRoot
}

// revealAIPath shows a file or folder in Explorer for the code editor: only
// one inside a folder the person gave the assistant, so the page cannot
// point Explorer anywhere else.
func revealAIPath(path string) {
	if converted, ok := windowsPath(path); ok {
		path = converted
	}
	real, err := aiRootFor(path)
	if err != nil {
		return
	}
	revealFile(real)
}

// windowsPath turns Git Bash's /d/code/shop into D:\code\shop.
func windowsPath(path string) (string, bool) {
	match := msysPathPattern.FindStringSubmatch(path)
	if match == nil {
		return "", false
	}
	rest := strings.ReplaceAll(match[2], "/", `\`)
	if rest == "" {
		rest = `\`
	}
	return strings.ToUpper(match[1]) + ":" + rest, true
}

type wsScriptArgs struct {
	Root    string `json:"root"`
	Script  string `json:"script"`
	Seconds int    `json:"seconds"`
}

type wsScriptResult struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exitCode"`
	TimedOut bool   `json:"timedOut,omitempty"`
}

// opWorkspaceScript runs a workspace script with Git Bash in a granted
// folder. The process tree is ended when the run is stopped or the time is
// up; background jobs the script starts on purpose outlive it.
func opWorkspaceScript(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args wsScriptArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
	}
	bash := gitBash()
	if bash == "" {
		return nil, errNoGitBash
	}
	seconds := args.Seconds
	if seconds <= 0 || seconds > wsMaxSeconds {
		seconds = 120
	}
	command := exec.Command(bash, "--noprofile", "--norc", "-s")
	command.Dir = root
	command.Stdin = strings.NewReader(args.Script)
	command.Env = append(os.Environ(), "CHERE_INVOKING=1", "MSYSTEM=MINGW64", "LANG=C.UTF-8", "SERVER_PANEL_AI=1")
	command.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
	output := &limitedBuffer{limit: wsOutputLimit}
	command.Stdout, command.Stderr = output, output
	// A background process left holding the output must not hold the answer.
	command.WaitDelay = 3 * time.Second
	job, _ := newKillJob()
	if err := command.Start(); err != nil {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		return nil, err
	}
	if job != 0 {
		if process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(command.Process.Pid)); err == nil {
			_ = windows.AssignProcessToJobObject(job, process)
			_ = windows.CloseHandle(process)
		}
		defer windows.CloseHandle(job)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	result := wsScriptResult{}
	select {
	case err = <-done:
	case <-timer.C:
		result.TimedOut = true
		killTree(job, command)
		err = <-done
	case <-ctx.Done():
		killTree(job, command)
		<-done
		return nil, ctx.Err()
	}
	result.Output = output.String()
	if command.ProcessState != nil {
		result.ExitCode = command.ProcessState.ExitCode()
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
		return nil, err
	}
	return result, nil
}

func killTree(job windows.Handle, command *exec.Cmd) {
	if job != 0 {
		_ = windows.TerminateJobObject(job, 1)
	}
	// Git's bash.exe starts the real bash, which may have started its
	// children before joining the job: end the tree by parent too.
	if command.Process != nil {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(command.Process.Pid))
		kill.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		_ = kill.Run()
	}
	if command.Process != nil {
		_ = command.Process.Kill()
	}
}

// newKillJob is a job object the script's processes join, so a stop ends
// the whole tree (node, go build…), not only bash. Without
// KILL_ON_JOB_CLOSE: a dev server started in the background survives.
func newKillJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	_, _ = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return job, nil
}

// limitedBuffer keeps the first limit bytes and counts the rest.
type limitedBuffer struct {
	mu      sync.Mutex
	buffer  bytes.Buffer
	limit   int
	dropped int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := b.limit - b.buffer.Len()
	if room > 0 {
		b.buffer.Write(p[:min(room, len(p))])
	}
	if len(p) > room {
		b.dropped += len(p) - max(room, 0)
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dropped > 0 {
		return b.buffer.String() + fmt.Sprintf("\n…(%d more bytes)", b.dropped)
	}
	return b.buffer.String()
}

type wsPutArgs struct {
	Root string `json:"root"`
	File string `json:"file"`
	Data string `json:"data"`
}

// opWorkspacePut writes a whole file inside a granted folder: to a
// temporary file beside it, then renamed over it.
func opWorkspacePut(_ context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args wsPutArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
	}
	file, ok := windowsPath(args.File)
	if !ok {
		file = args.File
	}
	file = filepath.Clean(file)
	if !filepath.IsAbs(file) || !within(root, file) && !withinFold(root, file) {
		return nil, errOutsideRoot
	}
	data, err := base64.StdEncoding.DecodeString(args.Data)
	if err != nil {
		return nil, err
	}
	if len(data) > wsPutLimit {
		return nil, errors.New("the file is larger than 32 MB")
	}
	dir := filepath.Dir(file)
	if err := verifyAncestorWithinRoot(root, dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// The folder, links resolved, must still be inside the root.
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil || !(strings.EqualFold(realDir, root) || within(root, realDir) || withinFold(root, realDir)) {
		return nil, errOutsideRoot
	}
	if info, err := os.Lstat(file); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if real, err := filepath.EvalSymlinks(file); err != nil || !withinFold(root, real) {
			return nil, errOutsideRoot
		}
	}
	temp, err := os.CreateTemp(dir, ".sp-put-*")
	if err != nil {
		return nil, err
	}
	name := temp.Name()
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		_ = os.Remove(name)
		return nil, err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(name)
		return nil, err
	}
	if err := os.Rename(name, file); err != nil {
		_ = os.Remove(name)
		return nil, err
	}
	return map[string]any{"bytes": len(data)}, nil
}

// verifyAncestorWithinRoot walks up from dir to the deepest existing ancestor
// and checks that its symlink-resolved path stays within root, preventing
// os.MkdirAll from following a symlink outside the granted workspace.
func verifyAncestorWithinRoot(root, dir string) error {
	cur := filepath.Clean(dir)
	for {
		if _, err := os.Lstat(cur); err == nil {
			realCur, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return errOutsideRoot
			}
			if !(strings.EqualFold(realCur, root) || within(root, realCur) || withinFold(root, realCur)) {
				return errOutsideRoot
			}
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return errOutsideRoot
		}
		cur = parent
	}
}

// withinFold is within, ignoring case (Windows paths).
func withinFold(root, path string) bool {
	return within(strings.ToLower(root), strings.ToLower(path))
}

// addAIRoot asks for a folder the assistant may work in. From the code
// editor the question names a project, and start (a folder added before)
// is where the dialog opens.
func (a *App) addAIRoot(w *Window, purpose, start string) {
	caption := a.t("选择让 AI 助手工作的项目文件夹", "Choose a project folder the AI assistant may work in")
	if purpose == "ide" {
		caption = a.t("选择要打开的项目文件夹", "Choose the project folder to open")
	}
	a.pickFolderAsyncFrom(w, caption, start, func(path string) { a.addAIRootPath(w, path) })
}

func (a *App) addAIRootPath(w *Window, path string) {
	// Check the folder as picked and with links and 8.3 short names
	// resolved, the form aiRootFor checks it in on every use.
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = path
	}
	if refusedAIRoot(path) || refusedAIRoot(real) {
		w.emit(map[string]any{"t": "aiFolders", "error": a.t("请选择一个项目文件夹，不能是整个磁盘、Windows 或 Program Files 目录、整个用户目录或客户端自己的目录", errAIRootRefuse.Error())})
		return
	}
	for _, root := range a.config.AIRoots {
		if strings.EqualFold(root.Path, path) {
			w.emit(map[string]any{"t": "aiFolders", "added": root.Path})
			return
		}
	}
	a.config.AIRoots = append(a.config.AIRoots, LocalRoot{ID: randomToken()[:12], Path: path})
	if len(a.config.AIRoots) > maxAIRoots {
		a.config.AIRoots = a.config.AIRoots[len(a.config.AIRoots)-maxAIRoots:]
	}
	a.config.save()
	setAIRoots(a.config.AIRoots)
	w.emit(map[string]any{"t": "aiFolders", "added": path})
	w.pushState()
}

func (a *App) removeAIRoot(w *Window, id string) {
	kept := a.config.AIRoots[:0]
	for _, root := range a.config.AIRoots {
		if root.ID != id {
			kept = append(kept, root)
		}
	}
	a.config.AIRoots = kept
	a.config.save()
	setAIRoots(a.config.AIRoots)
	w.emit(map[string]any{"t": "aiFolders"})
}

// serveAIFolders tells the page which folders the assistant may use here,
// and this computer's device ID for opening one as a workspace.
func (g *Gateway) serveAIFolders(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	// native: the code editor reads and writes files here without Git Bash (r519).
	_ = json.NewEncoder(writer).Encode(map[string]any{"deviceId": deviceID(), "folders": listAIRoots(), "bash": gitBash() != "", "native": true})
}
