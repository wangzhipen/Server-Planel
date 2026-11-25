// Package fileops adds file manager operations that the file session does
// not have: a recycle bin, content search, permissions on many paths at
// once, archives as background tasks, and saved versions of edited files.
// The host side runs as POSIX shell through the panel's command channel,
// so Linux hosts get them without an Agent upgrade; versions stay in the
// panel's database.
package fileops

import (
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	ErrInvalid     = errors.New("invalid file operation")
	ErrUnsupported = errors.New("this operation needs a Linux host")
	ErrNotFound    = errors.New("not found")
)

// TrashDir is the recycle bin's folder at the top of each filesystem, so a
// deleted path is only renamed, never copied.
const TrashDir = ".server-panel-trash"

var quote = shellquote.Quote

// CleanPath accepts an absolute POSIX path without control characters.
func CleanPath(value string) (string, error) {
	if value == "" || !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\x00\r\n") || len(value) > 4096 {
		return "", fmt.Errorf("%w: path %q", ErrInvalid, value)
	}
	return path.Clean(value), nil
}

var trashPathPattern = regexp.MustCompile(`^(/.*)?/` + regexp.QuoteMeta(TrashDir) + `/[0-9a-f]{16}$`)

// TrashCommand moves target into the recycle bin of its filesystem as id
// and prints "SPTRASH <dir:0|1> <bytes> <trash path>".
func TrashCommand(target, id string) string {
	p := quote(target)
	return strings.Join([]string{
		"p=" + p,
		`[ -e "$p" ] || [ -L "$p" ] || { echo 'not found' >&2; exit 2; }`,
		`m=$(df -P -- "$p" 2>/dev/null | awk 'NR==2{print $NF}')`,
		`[ -n "$m" ] || m=/`,
		`b="${m%/}/` + TrashDir + `"`,
		`mkdir -p -- "$b" && chmod 700 -- "$b" || exit 3`,
		`d=0; [ -d "$p" ] && [ ! -L "$p" ] && d=1`,
		`s=$(stat -c %s -- "$p" 2>/dev/null || echo 0)`,
		`t="$b/` + id + `"`,
		`mv -- "$p" "$t" || exit 4`,
		`printf 'SPTRASH %s %s %s\n' "$d" "$s" "$t"`,
	}, "\n")
}

// ParseTrash reads TrashCommand's output.
func ParseTrash(output string) (isDir bool, size int64, trashPath string, err error) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "SPTRASH ") {
			continue
		}
		fields := strings.SplitN(strings.TrimPrefix(line, "SPTRASH "), " ", 3)
		if len(fields) != 3 || !trashPathPattern.MatchString(fields[2]) {
			break
		}
		size, _ = strconv.ParseInt(fields[1], 10, 64)
		return fields[0] == "1", size, fields[2], nil
	}
	return false, 0, "", errors.New("the recycle bin did not confirm the move")
}

// RestoreCommand moves a trashed path back, never over an existing one.
func RestoreCommand(trashPath, original string) (string, error) {
	if !trashPathPattern.MatchString(trashPath) {
		return "", fmt.Errorf("%w: recycle bin path", ErrInvalid)
	}
	return strings.Join([]string{
		"t=" + quote(trashPath) + "; o=" + quote(original),
		`[ -e "$t" ] || [ -L "$t" ] || { echo 'gone from the recycle bin' >&2; exit 2; }`,
		`if [ -e "$o" ] || [ -L "$o" ]; then echo 'the original path exists again' >&2; exit 17; fi`,
		`mkdir -p -- "$(dirname -- "$o")" && mv -- "$t" "$o"`,
	}, "\n"), nil
}

// PurgeCommand deletes a trashed path for good.
func PurgeCommand(trashPath string) (string, error) {
	if !trashPathPattern.MatchString(trashPath) {
		return "", fmt.Errorf("%w: recycle bin path", ErrInvalid)
	}
	return "rm -rf -- " + quote(trashPath), nil
}

// GrepHit is one matching line of a content search.
type GrepHit struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

const (
	grepFileHits = 3
	grepMaxLines = 300
)

// GrepCommand searches text files under dir for a fixed string.
func GrepCommand(dir, query string, ignoreCase bool) (string, error) {
	if query == "" || len(query) > 200 || strings.ContainsAny(query, "\x00\r\n") {
		return "", fmt.Errorf("%w: search text", ErrInvalid)
	}
	flags := "-rIHn -F"
	if ignoreCase {
		flags += " -i"
	}
	return fmt.Sprintf("R=$(realpath -e -- %s 2>/dev/null || readlink -f -- %s 2>/dev/null) || exit 0; grep %s -m %d --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=%s --exclude-dir=proc --exclude-dir=sys -e %s -- \"$R\" 2>/dev/null | head -n %d | cut -c1-600; true",
		quote(dir), quote(dir), flags, grepFileHits, TrashDir, quote(query), grepMaxLines), nil
}

// ParseGrep reads "path:line:text" lines.
func ParseGrep(output string) []GrepHit {
	hits := []GrepHit{}
	for _, raw := range strings.Split(output, "\n") {
		raw = strings.TrimRight(raw, "\r")
		if raw == "" || !strings.HasPrefix(raw, "/") {
			continue
		}
		// The path may hold ':'; the line number is the first ":<digits>:".
		for index := strings.Index(raw, ":"); index >= 0; {
			rest := raw[index+1:]
			end := strings.Index(rest, ":")
			if end > 0 {
				if number, err := strconv.Atoi(rest[:end]); err == nil {
					hits = append(hits, GrepHit{Path: raw[:index], Line: number, Text: strings.TrimSpace(rest[end+1:])})
					break
				}
			}
			next := strings.Index(rest, ":")
			if next < 0 {
				break
			}
			index += next + 1
		}
	}
	return hits
}

var (
	octalMode    = regexp.MustCompile(`^[0-7]{3,4}$`)
	symbolicMode = regexp.MustCompile(`^[ugoa]*[-+=][rwxXst]*(,[ugoa]*[-+=][rwxXst]*)*$`)
	accountName  = regexp.MustCompile(`^([a-z_][a-z0-9_.-]{0,31}\$?|[0-9]{1,10})$`)
)

// PermissionsCommand changes mode and/or owner of paths.
func PermissionsCommand(paths []string, mode, owner, group string, recursive bool) (string, error) {
	if len(paths) == 0 || len(paths) > 500 {
		return "", fmt.Errorf("%w: pick 1 to 500 paths", ErrInvalid)
	}
	if mode == "" && owner == "" && group == "" {
		return "", fmt.Errorf("%w: nothing to change", ErrInvalid)
	}
	if mode != "" && !octalMode.MatchString(mode) && !symbolicMode.MatchString(mode) {
		return "", fmt.Errorf("%w: mode %q", ErrInvalid, mode)
	}
	if owner != "" && !accountName.MatchString(owner) || group != "" && !accountName.MatchString(group) {
		return "", fmt.Errorf("%w: owner or group", ErrInvalid)
	}
	quoted := make([]string, len(paths))
	for index, item := range paths {
		quoted[index] = quote(item)
	}
	list := strings.Join(quoted, " ")
	flag := ""
	if recursive {
		flag = "-R "
	}
	steps := []string{}
	if mode != "" {
		steps = append(steps, "chmod "+flag+"-- "+mode+" "+list)
	}
	if owner != "" || group != "" {
		spec := owner
		if group != "" {
			spec += ":" + group
		}
		steps = append(steps, "chown "+flag+"-- "+quote(spec)+" "+list)
	}
	return strings.Join(steps, " && "), nil
}

// ArchiveRequest is a compress or extract job.
type ArchiveRequest struct {
	Mode string `json:"mode"` // create | extract
	// Create: Items (names in Dir) into Dir/Name with Format zip or tar.gz.
	Dir    string   `json:"dir"`
	Items  []string `json:"items"`
	Name   string   `json:"name"`
	Format string   `json:"format"`
	// Extract: Archive into Target (a new folder).
	Archive string `json:"archive"`
	Target  string `json:"target"`
	// Exclude holds name patterns left out of a new archive; the service sets
	// it for members without manage permission, never the request.
	Exclude []string `json:"-"`
}

func plainName(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, "/\x00\r\n") && len(value) <= 255
}

// ArchiveCommand builds the job; it never overwrites an existing archive
// or folder.
func ArchiveCommand(request ArchiveRequest) (string, error) {
	switch request.Mode {
	case "create":
		dir, err := CleanPath(request.Dir)
		if err != nil {
			return "", err
		}
		if !plainName(request.Name) || len(request.Items) == 0 || len(request.Items) > 500 {
			return "", fmt.Errorf("%w: archive name or items", ErrInvalid)
		}
		items := make([]string, 0, len(request.Items))
		for _, item := range request.Items {
			if !plainName(item) {
				return "", fmt.Errorf("%w: item %q", ErrInvalid, item)
			}
			items = append(items, quote(item))
		}
		name := request.Name
		var build string
		switch request.Format {
		case "tar.gz":
			if !strings.HasSuffix(name, ".tar.gz") && !strings.HasSuffix(name, ".tgz") {
				name += ".tar.gz"
			}
			excludes := ""
			for _, pattern := range request.Exclude {
				excludes += " --exclude=" + quote(pattern)
			}
			build = "tar -czf " + quote(name) + excludes + " -- " + strings.Join(items, " ")
		case "zip":
			if !strings.HasSuffix(name, ".zip") {
				name += ".zip"
			}
			build = "command -v zip >/dev/null 2>&1 || { echo 'zip is not installed on the host' >&2; exit 127; }; "
			if len(request.Exclude) == 0 {
				build += "zip -qry " + quote(name) + " -- " + strings.Join(items, " ")
			} else {
				// zip's own exclude list cannot follow "--", so find lists
				// the files and prunes the excluded names.
				paths := make([]string, 0, len(request.Items))
				for _, item := range request.Items {
					paths = append(paths, quote("./"+item))
				}
				prune := make([]string, 0, len(request.Exclude))
				for _, pattern := range request.Exclude {
					prune = append(prune, "-name "+quote(pattern))
				}
				build += "find " + strings.Join(paths, " ") + ` \( ` + strings.Join(prune, " -o ") + ` \) -prune -o -print | zip -qy ` + quote(name) + " -@"
			}
		default:
			return "", fmt.Errorf("%w: format", ErrInvalid)
		}
		return "cd -- " + quote(dir) + " || exit 2\n" +
			"if [ -e " + quote(name) + " ]; then echo 'the archive already exists' >&2; exit 17; fi\n" +
			build + "\nprintf 'SPARCHIVE %s\\n' \"$(stat -c %s -- " + quote(name) + ")\"", nil
	case "extract":
		archive, err := CleanPath(request.Archive)
		if err != nil {
			return "", err
		}
		target, err := CleanPath(request.Target)
		if err != nil || target == "/" {
			return "", fmt.Errorf("%w: target folder", ErrInvalid)
		}
		lower := strings.ToLower(archive)
		var unpack string
		var check string
		tarCheck := "TLIST=$(tar -tvf " + quote(archive) + " 2>/dev/null) || { echo 'cannot inspect archive' >&2; exit 22; }\nif printf '%s\\n' \"$TLIST\" | grep -Eq '^[lhcb]| (^|/)\\.\\.(/|$)| /'; then echo 'archive contains unsafe links or paths' >&2; exit 22; fi\n"
		switch {
		case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
			check = tarCheck
			unpack = "tar -xzf " + quote(archive) + " -C " + quote(target) + " --no-same-owner --no-same-permissions"
		case strings.HasSuffix(lower, ".tar.xz") || strings.HasSuffix(lower, ".txz"):
			check = tarCheck
			unpack = "tar -xJf " + quote(archive) + " -C " + quote(target) + " --no-same-owner --no-same-permissions"
		case strings.HasSuffix(lower, ".tar.bz2") || strings.HasSuffix(lower, ".tbz2"):
			check = tarCheck
			unpack = "tar -xjf " + quote(archive) + " -C " + quote(target) + " --no-same-owner --no-same-permissions"
		case strings.HasSuffix(lower, ".tar"):
			check = tarCheck
			unpack = "tar -xf " + quote(archive) + " -C " + quote(target) + " --no-same-owner --no-same-permissions"
		case strings.HasSuffix(lower, ".zip"):
			check = "command -v unzip >/dev/null 2>&1 || { echo 'unzip is not installed on the host' >&2; exit 127; }\nZLIST=$(unzip -Z1 " + quote(archive) + " 2>/dev/null) || { echo 'cannot inspect zip archive' >&2; exit 22; }\nif printf '%s\\n' \"$ZLIST\" | grep -Eq '^/|(^|/)\\.\\.(/|$)'; then echo 'archive contains unsafe paths' >&2; exit 22; fi\nif unzip -Z " + quote(archive) + " 2>/dev/null | grep -Eq '^l'; then echo 'archive contains unsafe symlinks' >&2; exit 22; fi\n"
			unpack = "unzip -q -n " + quote(archive) + " -d " + quote(target)
		case strings.HasSuffix(lower, ".gz"):
			unpack = "gzip -dc -- " + quote(archive) + " > " + quote(path.Join(target, strings.TrimSuffix(path.Base(archive), path.Ext(archive))))
		default:
			return "", fmt.Errorf("%w: unknown archive type", ErrInvalid)
		}
		return "if [ -e " + quote(target) + " ]; then echo 'the target folder already exists' >&2; exit 17; fi\n" +
			check +
			"mkdir -p -- " + quote(target) + " || exit 3\n" +
			unpack + " || { s=$?; echo 'extraction failed' >&2; exit $s; }\n" +
			"printf 'SPARCHIVE %s\\n' \"$(du -sk -- " + quote(target) + " | cut -f1)\"", nil
	}
	return "", fmt.Errorf("%w: mode", ErrInvalid)
}
