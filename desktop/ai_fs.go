package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Native file operations for workspaces on this computer (r519). The code
// editor browses, reads, saves, creates, moves, deletes and searches files
// here without Git for Windows: the panel sends "ws.fs" with an action and
// paths relative to a granted folder, and gets back the same facts its
// scripts read on a Linux host. Every path is checked against the folder,
// links resolved, as ws.put does. Git, the assistant's shell tools and run
// commands still use Git Bash (ws.sh) where they need a POSIX shell.

const (
	fsTreeLimit      = 1500
	fsTreeCollect    = 20000
	fsReadDefault    = 4 << 20
	fsGrepFileLimit  = 2 << 20
	fsGrepLineChars  = 400
	fsGrepDeadline   = 20 * time.Second
	fsProbeDeadline  = 10 * time.Second
	fsProbeMaxCount  = 200000
	fsPanelDir       = ".server-panel"
	fsSnapshotPrefix = fsPanelDir + "/snapshots/"
	fsTrashPrefix    = fsPanelDir + "/trash/"
)

var (
	errFSNotDir    = errors.New("not a directory")
	errFSExists    = errors.New("已经有同名的文件或文件夹")
	errFSMissing   = errors.New("源路径不存在")
	errFSTarget    = errors.New("目标已存在，不覆盖")
	errFSIsDir     = errors.New("这是目录，不是文件")
	errFSBadAction = errors.New("unknown file operation")
	errFSPanelPath = errors.New("the snapshot path is not in the panel's folder")
	makeTarget     = regexp.MustCompile(`^([A-Za-z0-9_.-]+):`)
)

// fsProbeMarkers and fsProbeTools are what the panel's probe script looks
// for on a host (internal/aitools/workspace.go probeScript).
var (
	fsProbeMarkers = []string{"package.json", "go.mod", "pyproject.toml", "requirements.txt", "setup.py", "Pipfile", "Cargo.toml", "pom.xml", "build.gradle", "composer.json", "Gemfile", "Dockerfile", "docker-compose.yml", "docker-compose.yaml", "compose.yaml", "Makefile", "pnpm-lock.yaml", "yarn.lock", "package-lock.json", "bun.lockb", "manage.py", "artisan", "index.html", "tsconfig.json", "vite.config.ts", "vite.config.js", "next.config.js", "nuxt.config.ts", ".env.example", "README.md"}
	fsProbeTools   = []string{"rg", "git", "node", "npm", "pnpm", "yarn", "bun", "go", "python", "python3", "pip", "java", "mvn", "php", "composer", "cargo", "docker", "gopls", "typescript-language-server", "basedpyright-langserver", "pyright-langserver", "pylsp", "rust-analyzer", "clangd", "jdtls", "dlv"}
)

type fsArgs struct {
	Action     string   `json:"action"`
	Root       string   `json:"root"`
	QuickProbe bool     `json:"quickProbe"`
	Path       string   `json:"path"`
	To         string   `json:"to"`
	Snap       string   `json:"snap"`
	Trash      string   `json:"trash"`
	Move       bool     `json:"move"`
	Data       string   `json:"data"`
	Expected   string   `json:"expected"`
	Depth      int      `json:"depth"`
	Hidden     bool     `json:"hidden"`
	Skip       []string `json:"skip"`
	Max        int      `json:"max"`
	WithData   bool     `json:"withData"`
	Offset     int      `json:"offset"`
	Length     int      `json:"length"`
	Pattern    string   `json:"pattern"`
	Regex      bool     `json:"regex"`
	IgnoreCase bool     `json:"ignoreCase"`
	Glob       string   `json:"glob"`
	FilesOnly  bool     `json:"filesOnly"`
	Context    int      `json:"context"`
	Limit      int      `json:"limit"`
	Secret     []string `json:"secret"`
	Also       []string `json:"also"`
}

func init() {
	clientOps["ws.fs"] = opWorkspaceFS
}

func opWorkspaceFS(ctx context.Context, _ *Gateway, raw json.RawMessage) (any, error) {
	var args fsArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	root, err := aiRootFor(args.Root)
	if err != nil {
		return nil, err
	}
	return runFS(ctx, root, args)
}

// runFS does one action in root (a granted folder, links resolved).
func runFS(ctx context.Context, root string, args fsArgs) (any, error) {
	switch args.Action {
	case "probe":
		return fsProbe(ctx, root, args.QuickProbe), nil
	case "tree":
		return fsTree(root, args)
	case "read":
		return fsRead(root, args)
	case "write":
		return fsWrite(root, args)
	case "snapshot":
		return fsSnapshot(root, args)
	case "restore":
		return fsRestore(root, args)
	case "mkdir":
		return fsMkdir(root, args)
	case "move":
		return fsMove(root, args)
	case "grep":
		return fsGrep(ctx, root, args)
	}
	return nil, errFSBadAction
}

// fsPath is a path the panel gave (forward slashes, relative to root) under
// root. The deepest part that exists, links resolved, must stay in root.
func fsPath(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" || rel == "." {
		return root, nil
	}
	if strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || filepath.IsAbs(filepath.FromSlash(rel)) || filepath.VolumeName(filepath.FromSlash(rel)) != "" {
		return "", errOutsideRoot
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if !strings.EqualFold(full, root) && !within(root, full) && !withinFold(root, full) {
		return "", errOutsideRoot
	}
	if err := verifyAncestorWithinRoot(root, full); err != nil {
		return "", err
	}
	return full, nil
}

// fsRel is full relative to root, with forward slashes.
func fsRel(root, full string) string {
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return filepath.ToSlash(full)
	}
	return filepath.ToSlash(rel)
}

func fsDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fsExists(full string) bool {
	_, err := os.Lstat(full)
	return err == nil
}

// fsProbe reports what the panel's probe script prints on a host, as the
// same KEY value lines.
func fsProbe(ctx context.Context, root string, skipInventory bool) map[string]any {
	lines := []string{"ROOT " + root}
	if fsExists(filepath.Join(root, ".git")) {
		lines = append(lines, "GIT")
	}
	for _, name := range fsProbeMarkers {
		if fsExists(filepath.Join(root, name)) {
			lines = append(lines, "FILE "+name)
		}
	}
	for _, name := range fsProbeTools {
		if found, err := exec.LookPath(name); err == nil && !strings.Contains(strings.ToLower(found), `\windowsapps\`) {
			lines = append(lines, "CMD "+name)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil && len(data) < 1<<20 {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			names := make([]string, 0, len(pkg.Scripts))
			for name := range pkg.Scripts {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names[:min(len(names), 40)] {
				command, _ := json.Marshal(pkg.Scripts[name])
				lines = append(lines, fmt.Sprintf("PKG \"%s\": %s,", name, command))
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "Makefile")); err == nil && len(data) < 1<<20 {
		count := 0
		for _, line := range strings.Split(string(data), "\n") {
			if match := makeTarget.FindStringSubmatch(line); match != nil && count < 30 {
				lines = append(lines, "MAKE "+match[1])
				count++
			}
		}
	}
	if !skipInventory {
		count, size := fsCount(ctx, root)
		lines = append(lines, "COUNT "+strconv.Itoa(count), "SIZE "+fsSizeText(size))
	}
	return map[string]any{"output": strings.Join(lines, "\n")}
}

// fsCount counts the files under root and their size, skipping the build
// and dependency folders, for a few seconds at most.
func fsCount(ctx context.Context, root string) (int, int64) {
	deadline := time.Now().Add(fsProbeDeadline)
	count, size := 0, int64(0)
	_ = filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) || count > fsProbeMaxCount {
			return fs.SkipAll
		}
		if entry.IsDir() {
			if full != root && fsSkipped(entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() {
			count++
			if info, err := entry.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return count, size
}

// fsSkipped are the folders the panel's scripts leave out (workspaceSkipDirs).
func fsSkipped(name string) bool {
	switch name {
	case ".git", "node_modules", "dist", "build", "target", "vendor", ".venv", "venv", "__pycache__", ".next", ".nuxt", ".cache", ".server-panel", "coverage":
		return true
	}
	return false
}

func fsSizeText(size int64) string {
	switch {
	case size >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(size)/(1<<30))
	case size >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(size)/(1<<10))
	}
	return strconv.FormatInt(size, 10)
}

// fsTree lists a folder like the panel's find script: "d|f|l size path"
// lines, paths relative to the folder, sorted, at most fsTreeLimit.
func fsTree(root string, args fsArgs) (any, error) {
	base, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(base)
	if err != nil || !info.IsDir() {
		return nil, errFSNotDir
	}
	depth := args.Depth
	if depth <= 0 || depth > 8 {
		depth = 3
	}
	skip := map[string]bool{}
	for _, name := range args.Skip {
		skip[name] = true
	}
	entries := []string{}
	full := false
	_ = filepath.WalkDir(base, func(current string, entry fs.DirEntry, err error) error {
		if err != nil || current == base {
			return nil
		}
		if len(entries) >= fsTreeCollect {
			full = true
			return fs.SkipAll
		}
		name := entry.Name()
		hidden := strings.HasPrefix(name, ".") && name != "."
		if skip[name] || (hidden && !args.Hidden) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel := fsRel(base, current)
		kind, size := "f", int64(0)
		switch {
		case entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			kind = "l"
		case entry.IsDir():
			kind = "d"
		default:
			if info, err := entry.Info(); err == nil {
				size = info.Size()
			}
		}
		entries = append(entries, kind+" "+strconv.FormatInt(size, 10)+" "+rel)
		if entry.IsDir() && strings.Count(rel, "/")+1 >= depth {
			return fs.SkipDir
		}
		return nil
	})
	sort.Slice(entries, func(i, j int) bool {
		return treePath(entries[i]) < treePath(entries[j])
	})
	truncated := full || len(entries) > fsTreeLimit
	if len(entries) > fsTreeLimit {
		entries = entries[:fsTreeLimit]
	}
	return map[string]any{"output": strings.Join(entries, "\n"), "truncated": truncated}, nil
}

func treePath(line string) string {
	parts := strings.SplitN(line, " ", 3)
	if len(parts) < 3 {
		return line
	}
	return parts[2]
}

// fsRead says what a path is and, for a file, its size, line count and
// SHA-256, and (withData) its content up to max bytes.
func fsRead(root string, args fsArgs) (any, error) {
	full, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"real": fsRel(root, full)}
	if real, err := filepath.EvalSymlinks(full); err == nil {
		out["real"] = fsRel(root, real)
	}
	link, err := os.Lstat(full)
	if err != nil {
		out["kind"] = "missing"
		return out, nil
	}
	info, err := os.Stat(full)
	switch {
	case err != nil:
		out["kind"] = "other"
		return out, nil
	case info.IsDir():
		out["kind"] = "dir"
		out["link"] = link.Mode()&fs.ModeSymlink != 0
		return out, nil
	case !info.Mode().IsRegular():
		out["kind"] = "other"
		return out, nil
	}
	limit := args.Max
	if limit <= 0 {
		limit = fsReadDefault
	}
	out["kind"], out["size"] = "file", info.Size()
	if info.Size() > int64(max(limit, wsPutLimit)) {
		out["tooLarge"] = true
		return out, nil
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	out["size"], out["digest"], out["lines"] = len(data), fsDigest(data), bytes.Count(data, []byte("\n"))
	if len(data) > limit {
		out["tooLarge"] = true
		return out, nil
	}
	if args.WithData {
		// The panel reads a large file in pieces: the channel carries at most
		// 4 MB a message.
		start, end := min(max(args.Offset, 0), len(data)), len(data)
		if args.Length > 0 {
			end = min(start+args.Length, len(data))
		}
		out["data"] = base64.StdEncoding.EncodeToString(data[start:end])
	}
	return out, nil
}

// fsCurrent is the digest of what is at full now ("absent" for nothing).
func fsCurrent(full string) (string, error) {
	info, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(full); lerr != nil {
			return "absent", nil
		}
	}
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", errFSIsDir
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	return fsDigest(data), nil
}

// fsWrite replaces (or creates) a file if it still has the content the
// panel expects, through a temporary file beside it.
func fsWrite(root string, args fsArgs) (any, error) {
	full, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(full, root) {
		return nil, errOutsideRoot
	}
	current, err := fsCurrent(full)
	if err != nil {
		return nil, err
	}
	if args.Expected != "" && args.Expected != current {
		return map[string]any{"changed": true, "current": current}, nil
	}
	data, err := base64.StdEncoding.DecodeString(args.Data)
	if err != nil {
		return nil, err
	}
	if len(data) > wsPutLimit {
		return nil, errors.New("the file is larger than 32 MB")
	}
	if err := fsWriteFile(root, full, data); err != nil {
		return nil, err
	}
	return map[string]any{"written": true, "digest": fsDigest(data)}, nil
}

func fsWriteFile(root, full string, data []byte) error {
	dir := filepath.Dir(full)
	if err := verifyAncestorWithinRoot(root, dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(dir); err != nil || !(strings.EqualFold(real, root) || within(root, real) || withinFold(root, real)) {
		return errOutsideRoot
	}
	temp, err := os.CreateTemp(dir, ".sp-put-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, full); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// fsPanelPath is a path in the panel's own folder (snapshots, trash).
func fsPanelPath(root, rel, prefix string) (string, error) {
	clean := path.Clean(rel)
	if !strings.HasPrefix(clean, prefix) || strings.Contains(clean, "..") {
		return "", errFSPanelPath
	}
	return fsPath(root, clean)
}

// fsExcludePanel keeps the panel's folder out of git, as the host script does.
func fsExcludePanel(root string) {
	gitDir := filepath.Join(root, ".git")
	if info, err := os.Stat(gitDir); err != nil || !info.IsDir() {
		return
	}
	exclude := filepath.Join(gitDir, "info", "exclude")
	data, _ := os.ReadFile(exclude)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == fsPanelDir+"/" {
			return
		}
	}
	_ = os.MkdirAll(filepath.Dir(exclude), 0o755)
	file, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		_, _ = file.WriteString("\n")
	}
	_, _ = file.WriteString(fsPanelDir + "/\n")
}

// fsSnapshot keeps what a path is now, once per run: copied (or, with move,
// moved) to the snapshot, or a marker that it did not exist. It answers
// SAVED, ABSENT, KEPT or KEPTABSENT, as the host script does.
func fsSnapshot(root string, args fsArgs) (any, error) {
	full, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	snap, err := fsPanelPath(root, args.Snap, fsSnapshotPrefix)
	if err != nil {
		return nil, err
	}
	fsExcludePanel(root)
	if fsExists(snap) || fsExists(snap+".absent") {
		state := "KEPT"
		if !fsExists(snap) {
			state = "KEPTABSENT"
		}
		if args.Move {
			if err := os.RemoveAll(full); err != nil {
				return nil, err
			}
		}
		return map[string]any{"state": state}, nil
	}
	if err := os.MkdirAll(filepath.Dir(snap), 0o700); err != nil {
		return nil, err
	}
	if !fsExists(full) {
		if err := os.WriteFile(snap+".absent", nil, 0o600); err != nil {
			return nil, err
		}
		return map[string]any{"state": "ABSENT"}, nil
	}
	if args.Move {
		if err := os.Rename(full, snap); err != nil {
			return nil, err
		}
	} else if err := fsCopy(full, snap); err != nil {
		return nil, err
	}
	return map[string]any{"state": "SAVED"}, nil
}

// fsCopy copies a file or a folder, keeping modification times. Links are
// not followed (Windows needs a privilege to make them): they are left out.
func fsCopy(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	if !info.IsDir() {
		return fsCopyFile(from, to, info)
	}
	return filepath.WalkDir(from, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(to, strings.TrimPrefix(current, from))
		if entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return fsCopyFile(current, target, info)
	})
}

func fsCopyFile(from, to string, info fs.FileInfo) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	target, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		_ = target.Close()
		return err
	}
	if err := target.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(to, info.ModTime(), info.ModTime())
	return nil
}

// fsRestore puts a path back from its snapshot (or removes it when the run
// created it), unless it changed after the expected content; whatever is
// there now, and at each of also, goes to the trash first.
func fsRestore(root string, args fsArgs) (any, error) {
	full, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	trash, err := fsPanelPath(root, args.Trash, fsTrashPrefix)
	if err != nil {
		return nil, err
	}
	if args.Expected != "" {
		if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
			if current, err := fsCurrent(full); err == nil && current != args.Expected {
				return map[string]any{"state": "CHANGED"}, nil
			}
		}
	}
	toTrash := func(target, rel string) error {
		if !fsExists(target) {
			return nil
		}
		place, err := fsPath(root, path.Join(path.Clean(args.Trash), path.Clean(rel)))
		if err != nil || !within(trash, place) {
			if err == nil {
				err = errOutsideRoot
			}
			return err
		}
		if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
			return err
		}
		return os.Rename(target, place)
	}
	if err := toTrash(full, args.Path); err != nil {
		return nil, err
	}
	if args.Snap != "" {
		snap, err := fsPanelPath(root, args.Snap, fsSnapshotPrefix)
		if err != nil {
			return nil, err
		}
		if err := fsCopy(snap, full); err != nil {
			return nil, err
		}
	}
	for _, rel := range args.Also {
		other, err := fsPath(root, rel)
		if err != nil {
			return nil, err
		}
		if err := toTrash(other, rel); err != nil {
			return nil, err
		}
	}
	return map[string]any{"state": "RESTORED"}, nil
}

func fsMkdir(root string, args fsArgs) (any, error) {
	full, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(full, root) {
		return nil, errOutsideRoot
	}
	if fsExists(full) {
		return nil, errFSExists
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		return nil, err
	}
	return map[string]any{"made": true}, nil
}

func fsMove(root string, args fsArgs) (any, error) {
	from, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	to, err := fsPath(root, args.To)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(from, root) || strings.EqualFold(to, root) {
		return nil, errOutsideRoot
	}
	if !fsExists(from) {
		return nil, errFSMissing
	}
	// A rename that only changes letter case is the same file on Windows.
	if fsExists(to) && !strings.EqualFold(from, to) {
		return nil, errFSTarget
	}
	if err := verifyAncestorWithinRoot(root, filepath.Dir(to)); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(from, to); err != nil {
		return nil, err
	}
	return map[string]any{"moved": true}, nil
}

// fsGrep searches text like the panel's grep fallback: "path:line:text"
// lines (context lines "path-line-text", groups apart with "--"), paths
// relative to root. Binary, large and key files are left out.
func fsGrep(ctx context.Context, root string, args fsArgs) (any, error) {
	base, err := fsPath(root, args.Path)
	if err != nil {
		return nil, err
	}
	pattern := args.Pattern
	if pattern == "" || len(pattern) > 300 {
		return nil, errors.New("pattern is empty or too long")
	}
	var match func(string) bool
	if args.Regex {
		expression := pattern
		if args.IgnoreCase {
			expression = "(?i)" + expression
		}
		compiled, err := regexp.Compile(expression)
		if err != nil {
			return nil, fmt.Errorf("正则表达式不合法：%v", err)
		}
		match = compiled.MatchString
	} else if args.IgnoreCase {
		lower := strings.ToLower(pattern)
		match = func(line string) bool { return strings.Contains(strings.ToLower(line), lower) }
	} else {
		match = func(line string) bool { return strings.Contains(line, pattern) }
	}
	limit := args.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	contextLines := min(max(args.Context, 0), 5)
	skip := map[string]bool{}
	for _, name := range args.Skip {
		skip[name] = true
	}
	include := ""
	if args.Glob != "" {
		include = path.Base(filepath.ToSlash(args.Glob))
	}
	secret := func(name string) bool {
		for _, glob := range args.Secret {
			if ok, _ := filepath.Match(strings.ToLower(glob), strings.ToLower(name)); ok {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(fsGrepDeadline)
	out := []string{}
	timedOut := false
	searchFile := func(full string) {
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() || info.Size() > fsGrepFileLimit {
			return
		}
		data, err := os.ReadFile(full)
		if err != nil || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			return
		}
		rel := fsRel(root, full)
		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		last := -1
		for index, line := range lines {
			if len(out) >= limit {
				return
			}
			if !match(line) {
				continue
			}
			if args.FilesOnly {
				out = append(out, rel)
				return
			}
			start := max(index-contextLines, last+1)
			if contextLines > 0 && last >= 0 && start > last+1 {
				out = append(out, "--")
			}
			for before := start; before < index; before++ {
				out = append(out, fsGrepLine(rel, before+1, "-", lines[before]))
			}
			out = append(out, fsGrepLine(rel, index+1, ":", line))
			last = index
			for after := index + 1; after <= min(index+contextLines, len(lines)-1); after++ {
				if match(lines[after]) {
					break
				}
				out = append(out, fsGrepLine(rel, after+1, "-", lines[after]))
				last = after
			}
		}
	}
	info, err := os.Stat(base)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		searchFile(base)
	} else {
		_ = filepath.WalkDir(base, func(current string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ctx.Err() != nil || len(out) >= limit {
				return fs.SkipAll
			}
			if time.Now().After(deadline) {
				timedOut = true
				return fs.SkipAll
			}
			name := entry.Name()
			if entry.IsDir() {
				if current != base && skip[name] {
					return fs.SkipDir
				}
				return nil
			}
			if !entry.Type().IsRegular() || secret(name) {
				return nil
			}
			if include != "" {
				if ok, _ := filepath.Match(include, name); !ok {
					return nil
				}
			}
			searchFile(current)
			return nil
		})
	}
	return map[string]any{"output": strings.Join(out, "\n"), "timedOut": timedOut}, nil
}

func fsGrepLine(rel string, number int, separator, text string) string {
	text = strings.TrimRight(text, "\r")
	if len(text) > fsGrepLineChars {
		cut := fsGrepLineChars
		for cut > 0 && !utf8RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return rel + separator + strconv.Itoa(number) + separator + text
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }
