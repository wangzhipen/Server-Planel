package k8s

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Container files: browse, download, upload and delete inside a running
// container through exec, as the user (the cluster's RBAC decides on
// pods/exec). The container needs sh and the usual core tools (stat, cat,
// head, tar), which busybox provides; distroless images have none.

// FileTarget is a path in one container.
type FileTarget struct {
	Namespace string
	Pod       string
	Container string
	Path      string
}

// FileEntry is one directory entry.
type FileEntry struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // dir | file | link | other
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"` // unix seconds
	Mode     string `json:"mode"`
}

// MaxUpload bounds one uploaded file.
const MaxUpload = 512 << 20

const (
	maxFileEntries = 5000
	maxListOutput  = 4 << 20
)

// protectedPaths may not be deleted as a whole even by administrators: the
// container would stop working and the mistake is easy to make in a tree.
var protectedPaths = map[string]bool{"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true, "/lib": true, "/lib64": true, "/proc": true, "/sbin": true, "/sys": true, "/usr": true, "/var": true, "/run": true}

var errNoShell = fmt.Errorf("%w: this container has no shell or core tools (for example a distroless image); use the terminal's debug container instead", ErrInvalid)

func (s *Service) fileAccess(ctx context.Context, user hosts.User, clusterID string, target *FileTarget) (*Client, *Identity, Cluster, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, nil, Cluster{}, err
	}
	if !segment.MatchString(target.Namespace) || !segment.MatchString(target.Pod) || (target.Container != "" && !segment.MatchString(target.Container)) {
		return nil, nil, Cluster{}, ErrInvalid
	}
	if !strings.HasPrefix(target.Path, "/") || len(target.Path) > 4096 || strings.ContainsAny(target.Path, "\x00\n\r") {
		return nil, nil, Cluster{}, fmt.Errorf("%w: the path must be absolute", ErrInvalid)
	}
	target.Path = path.Clean(target.Path)
	if user.Role == RoleReadOnly {
		return nil, nil, Cluster{}, fmt.Errorf("%w: read-only users cannot open container files", ErrDenied)
	}
	if SystemNamespaces[target.Namespace] && user.Role != RoleAdmin {
		return nil, nil, Cluster{}, fmt.Errorf("%w: system namespaces are administrator-only", ErrDenied)
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, nil, Cluster{}, err
	}
	return client, s.Identity(ctx, user), cluster, nil
}

// fileNotFound and fileDenied read as plain messages but match ErrNotFound and
// ErrDenied, whose own text ("cluster not found") would mislead here.
type fileNotFound string

func (e fileNotFound) Error() string {
	return string(e) + " 不存在，或者不是这个操作需要的类型（文件/目录）"
}
func (e fileNotFound) Is(target error) bool { return target == ErrNotFound }

type fileDenied string

func (e fileDenied) Error() string {
	return "容器里没有 " + string(e) + " 的访问权限（容器以非 root 用户运行时常见）"
}
func (e fileDenied) Is(target error) bool { return target == ErrDenied }

// fileError turns a script's exit status into something a person can act on.
func fileError(err error, target FileTarget) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	switch {
	case strings.HasPrefix(message, "exit 2 "):
		return fileNotFound(target.Path)
	case strings.HasPrefix(message, "exit 3 "):
		return errNoShell
	case strings.HasPrefix(message, "exit 4 "):
		return fileDenied(target.Path)
	case strings.Contains(message, "executable file not found") || strings.Contains(message, "no such file or directory") && strings.Contains(message, "exec"):
		return errNoShell
	}
	return err
}

const listScript = `cd -- "$1" 2>/dev/null || { [ -d "$1" ] && exit 4; exit 2; }
command -v stat >/dev/null 2>&1 || exit 3
stat -c '%F|%s|%Y|%A|%n' -- .[!.]* ..?* * 2>/dev/null
exit 0`

// ListFiles lists a directory, directories first.
func (s *Service) ListFiles(ctx context.Context, user hosts.User, clusterID string, target FileTarget) ([]FileEntry, error) {
	client, as, _, err := s.fileAccess(ctx, user, clusterID, &target)
	if err != nil {
		return nil, err
	}
	var out limitedBuffer
	out.limit = maxListOutput
	err = execStream(ctx, client, as, target.Namespace, target.Pod, target.Container, []string{"sh", "-c", listScript, "sh", target.Path}, nil, &out)
	if err != nil {
		return nil, fileError(err, target)
	}
	return parseStat(out.Bytes()), nil
}

func parseStat(output []byte) []FileEntry {
	entries := []FileEntry{}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 64<<10), 64<<10)
	for scanner.Scan() && len(entries) < maxFileEntries {
		parts := strings.SplitN(scanner.Text(), "|", 5)
		if len(parts) != 5 || parts[4] == "" {
			continue
		}
		entry := FileEntry{Name: parts[4], Mode: parts[3]}
		entry.Size, _ = strconv.ParseInt(parts[1], 10, 64)
		entry.Modified, _ = strconv.ParseInt(parts[2], 10, 64)
		switch kind := parts[0]; {
		case kind == "directory":
			entry.Type = "dir"
		case strings.Contains(kind, "regular"):
			entry.Type = "file"
		case kind == "symbolic link":
			entry.Type = "link"
		default:
			entry.Type = "other"
		}
		entries = append(entries, entry)
	}
	// Directories first, then by name, like a file manager.
	sort.Slice(entries, func(i, j int) bool { return lessEntry(entries[i], entries[j]) })
	return entries
}

func lessEntry(a, b FileEntry) bool {
	if (a.Type == "dir") != (b.Type == "dir") {
		return a.Type == "dir"
	}
	return strings.ToLower(a.Name) < strings.ToLower(b.Name)
}

// DownloadFile copies a file, or a directory as a tar archive, to out.
func (s *Service) DownloadFile(ctx context.Context, user hosts.User, clusterID string, target FileTarget, out io.Writer) error {
	client, as, cluster, err := s.fileAccess(ctx, user, clusterID, &target)
	if err != nil {
		return err
	}
	script := `if [ -d "$1" ]; then command -v tar >/dev/null 2>&1 || exit 3; cd -- "$(dirname -- "$1")" && exec tar cf - -- "$(basename -- "$1")"; fi
[ -f "$1" ] || exit 2
[ -r "$1" ] || exit 4
exec cat -- "$1"`
	err = fileError(execStream(ctx, client, as, target.Namespace, target.Pod, target.Container, []string{"sh", "-c", script, "sh", target.Path}, nil, out), target)
	s.audit(ctx, user, "k8s.files.download", cluster, outcome(err), fmt.Sprintf("%s/%s %s %s", target.Namespace, target.Pod, target.Container, target.Path))
	return err
}

// UploadFile writes size bytes from body to the path, replacing a file
// that is there. It writes beside it first so a broken upload leaves the
// old file intact.
func (s *Service) UploadFile(ctx context.Context, user hosts.User, clusterID string, target FileTarget, size int64, body io.Reader) error {
	if size < 0 || size > MaxUpload {
		return fmt.Errorf("%w: files up to %d MB can be uploaded", ErrInvalid, MaxUpload>>20)
	}
	client, as, cluster, err := s.fileAccess(ctx, user, clusterID, &target)
	if err != nil {
		return err
	}
	if target.Path == "/" || strings.HasSuffix(target.Path, "/.") {
		return ErrInvalid
	}
	// The stream protocol cannot close stdin: head stops after size bytes.
	script := `[ -d "$(dirname -- "$2")" ] || exit 2
[ -d "$2" ] && exit 2
command -v head >/dev/null 2>&1 || exit 3
head -c "$1" > "$2.sp-upload" 2>/dev/null || exit 4
mv -f -- "$2.sp-upload" "$2"`
	err = fileError(execStream(ctx, client, as, target.Namespace, target.Pod, target.Container, []string{"sh", "-c", script, "sh", strconv.FormatInt(size, 10), target.Path}, io.LimitReader(body, size), nil), target)
	s.audit(ctx, user, "k8s.files.upload", cluster, outcome(err), fmt.Sprintf("%s/%s %s %s (%d bytes)", target.Namespace, target.Pod, target.Container, target.Path, size))
	return err
}

// DeleteFile removes a file, or a directory with everything in it.
func (s *Service) DeleteFile(ctx context.Context, user hosts.User, clusterID string, target FileTarget) error {
	client, as, cluster, err := s.fileAccess(ctx, user, clusterID, &target)
	if err != nil {
		return err
	}
	if protectedPaths[target.Path] {
		return fmt.Errorf("%w: %s cannot be deleted from the panel", ErrDenied, target.Path)
	}
	script := `[ -e "$1" ] || [ -L "$1" ] || exit 2
rm -rf -- "$1" 2>/dev/null || exit 4`
	err = fileError(execStream(ctx, client, as, target.Namespace, target.Pod, target.Container, []string{"sh", "-c", script, "sh", target.Path}, nil, nil), target)
	s.audit(ctx, user, "k8s.files.delete", cluster, outcome(err), fmt.Sprintf("%s/%s %s %s", target.Namespace, target.Pod, target.Container, target.Path))
	return err
}

func outcome(err error) string {
	if err != nil {
		return "failed"
	}
	return "success"
}

// limitedBuffer keeps the first limit bytes and drops the rest.
type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		if len(data) > room {
			b.Buffer.Write(data[:room])
		} else {
			b.Buffer.Write(data)
		}
	}
	return len(data), nil
}

// ReadFile returns the first limit bytes of a file and whether there was
// more, for reading configuration and logs without downloading.
func (s *Service) ReadFile(ctx context.Context, user hosts.User, clusterID string, target FileTarget, limit int) ([]byte, bool, error) {
	client, as, _, err := s.fileAccess(ctx, user, clusterID, &target)
	if err != nil {
		return nil, false, err
	}
	script := `[ -f "$2" ] || exit 2
[ -r "$2" ] || exit 4
command -v head >/dev/null 2>&1 || exit 3
exec head -c "$1" -- "$2"`
	var out limitedBuffer
	out.limit = limit + 1
	err = execStream(ctx, client, as, target.Namespace, target.Pod, target.Container, []string{"sh", "-c", script, "sh", strconv.Itoa(limit + 1), target.Path}, nil, &out)
	if err != nil {
		return nil, false, fileError(err, target)
	}
	data := out.Bytes()
	if len(data) > limit {
		return data[:limit], true, nil
	}
	return data, false, nil
}
