package aitools

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Browsing a Linux host's folders to pick a project (found by Joan, r518:
// opening a host project meant typing a path without seeing what was
// there). With no path it suggests the places projects and websites
// usually are; with a path it lists that folder, marking the folders that
// look like projects and the ones that can be opened.

// ideProjectMarkers are files whose presence makes a folder look like a
// project or a website.
var ideProjectMarkers = []string{".git", "package.json", "go.mod", "composer.json", "pyproject.toml", "requirements.txt", "Cargo.toml", "pom.xml", "build.gradle", "Gemfile", "manage.py", "artisan", "wp-config.php", "index.php", "index.html", "Dockerfile", "docker-compose.yml", "compose.yaml", "Makefile"}

// ideBrowseLimit bounds a listing.
const ideBrowseLimit = 500

var errBrowseMissing = errors.New("这个文件夹不存在，或没有权限打开")

func ideMarkerScript(dir string) string {
	parts := make([]string, 0, len(ideProjectMarkers))
	for _, name := range ideProjectMarkers {
		parts = append(parts, shQuote(name))
	}
	return `m=''; for f in ` + strings.Join(parts, " ") + `; do [ -e "` + dir + `/$f" ] && m="$m,$f"; done; m=${m#,}; [ -n "$m" ] || m=-`
}

// ideSuggestScript prints "Q path" for the usual places that exist and
// "S markers path" for folders in them that look like projects or sites.
var ideSuggestScript = strings.Join([]string{
	`for q in /var/www /www/wwwroot /srv /opt /home /root /data; do [ -d "$q" ] && echo "Q $q"; done`,
	`{ for d in /var/www/* /www/wwwroot/* /srv/* /srv/*/* /opt/* /home/*/* /home/*/*/* /root/* /root/*/* /data/* /data/*/* /usr/share/nginx/html; do`,
	`  [ -d "$d" ] || continue`,
	`  case "$d" in /opt/server-panel|/opt/server-panel/*|*/.*|*/node_modules|*/node_modules/*|*/vendor|*/vendor/*) continue;; esac`,
	`  ` + ideMarkerScript(`$d`),
	`  case "$d" in /var/www/*|/www/wwwroot/*) ;; *) [ "$m" = - ] && continue;; esac`,
	`  echo "S $m $d"`,
	`done; } 2>/dev/null | head -n 120`,
}, "\n")

// ideListScript lists folder D: "DIR real path", then "D markers name" for
// folders and "F size name" for files.
func ideListScript(dir string) string {
	return strings.Join([]string{
		`D=` + shQuote(dir),
		`cd -- "$D" 2>/dev/null || { echo 'ERR ` + errBrowseMissing.Error() + `'; exit 3; }`,
		`echo "DIR $(pwd -P)"`,
		`find . -mindepth 1 -maxdepth 1 \( -type d -o \( -type l -xtype d \) \) -printf '%f\n' 2>/dev/null | sort | head -n ` + strconv.Itoa(ideBrowseLimit+1) + ` | while IFS= read -r n; do`,
		`  ` + ideMarkerScript(`$n`),
		`  echo "D $m $n"`,
		`done`,
		`find . -mindepth 1 -maxdepth 1 -type f -printf '%s %f\n' 2>/dev/null | sort -k2 | head -n 201 | sed 's/^/F /'`,
	}, "\n")
}

// ideBrowseEntry is one folder in a listing or a suggestion.
type ideBrowseEntry struct {
	Name    string   `json:"name"`
	Path    string   `json:"path"`
	Markers []string `json:"markers"`
	Hidden  bool     `json:"hidden,omitempty"`
	// Open: the folder can be opened as a project; Enter: it can be
	// browsed into. Reason says why not.
	Open   bool   `json:"open"`
	Enter  bool   `json:"enter"`
	Reason string `json:"reason,omitempty"`
}

type ideBrowseFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func browseForbidden(dir string) bool {
	for _, prefix := range rootForbidden {
		if dir == prefix || strings.HasPrefix(dir, prefix+"/") {
			return true
		}
	}
	return false
}

func browseEntry(dir, name, markers string) ideBrowseEntry {
	full := path.Join(dir, name)
	entry := ideBrowseEntry{Name: name, Path: full, Markers: []string{}, Hidden: strings.HasPrefix(name, "."), Enter: !browseForbidden(full)}
	if markers != "-" && markers != "" {
		entry.Markers = strings.Split(markers, ",")
	}
	if _, err := cleanWorkspaceRoot(full); err != nil {
		entry.Reason = "系统目录或顶层目录，不能作为项目打开"
	} else {
		entry.Open = true
	}
	return entry
}

// IDEBrowse lists a folder on a Linux host for the person to pick a project
// from, or, with no folder, suggests where projects and websites are.
func (d *Deps) IDEBrowse(ctx context.Context, userID, role, hostID, dir string) (any, error) {
	if strings.TrimSpace(hostID) == "" {
		return nil, UserFacingError{errors.New("先选一台主机")}
	}
	ctx = WithIDE(ctx)
	call := ai.LocalCall{UserID: userID, Role: role, HostID: hostID, Arguments: map[string]any{"hostId": hostID}}
	if err := d.linuxHostForAI(ctx, call, hostID); err != nil {
		return forPerson(nil, err)
	}
	w := workspaceCall{ws: ai.Workspace{HostID: hostID, Root: "/"}, call: call}
	if strings.TrimSpace(dir) == "" {
		output, _, err := d.runInWorkspace(ctx, w, ideSuggestScript, 30*time.Second)
		if err != nil {
			return forPerson(nil, err)
		}
		places, suggestions := []string{}, []ideBrowseEntry{}
		for _, line := range strings.Split(output, "\n") {
			switch {
			case strings.HasPrefix(line, "Q /"):
				places = append(places, strings.TrimPrefix(line, "Q "))
			case strings.HasPrefix(line, "S "):
				markers, full, ok := strings.Cut(strings.TrimPrefix(line, "S "), " ")
				if !ok || !strings.HasPrefix(full, "/") {
					continue
				}
				entry := browseEntry(path.Dir(full), path.Base(full), markers)
				if entry.Open {
					entry.Name = full
					suggestions = append(suggestions, entry)
				}
			}
		}
		return map[string]any{"path": "", "places": places, "suggestions": suggestions}, nil
	}
	clean, err := cleanFilePath(dir, false)
	if err != nil {
		return nil, UserFacingError{err}
	}
	if browseForbidden(clean) {
		return nil, UserFacingError{errors.New("这是系统目录，里面不能打开项目")}
	}
	output, _, err := d.runInWorkspace(ctx, w, ideListScript(clean), 30*time.Second)
	if err != nil {
		return forPerson(nil, err)
	}
	real := clean
	dirs, files := []ideBrowseEntry{}, []ideBrowseFile{}
	truncated := false
	for _, line := range strings.Split(output, "\n") {
		switch {
		case strings.HasPrefix(line, "DIR /"):
			real = path.Clean(strings.TrimPrefix(line, "DIR "))
		case strings.HasPrefix(line, "D "):
			markers, name, ok := strings.Cut(strings.TrimPrefix(line, "D "), " ")
			if !ok || name == "" || strings.Contains(name, "/") {
				continue
			}
			if len(dirs) == ideBrowseLimit {
				truncated = true
				continue
			}
			dirs = append(dirs, browseEntry(real, name, markers))
		case strings.HasPrefix(line, "F "):
			size, name, ok := strings.Cut(strings.TrimPrefix(line, "F "), " ")
			if !ok || name == "" || strings.Contains(name, "/") {
				continue
			}
			if len(files) == 200 {
				truncated = true
				continue
			}
			n, _ := strconv.ParseInt(size, 10, 64)
			files = append(files, ideBrowseFile{Name: name, Size: n})
		}
	}
	if browseForbidden(real) {
		return nil, UserFacingError{errors.New("这是系统目录，里面不能打开项目")}
	}
	here := browseEntry(path.Dir(real), path.Base(real), "-")
	for _, file := range files {
		for _, marker := range ideProjectMarkers {
			if file.Name == marker {
				here.Markers = append(here.Markers, marker)
			}
		}
	}
	for _, entry := range dirs {
		if entry.Name == ".git" {
			here.Markers = append([]string{".git"}, here.Markers...)
		}
	}
	parent := ""
	if real != "/" {
		parent = path.Dir(real)
	}
	return map[string]any{"path": real, "parent": parent, "open": here.Open, "reason": here.Reason, "markers": here.Markers, "dirs": dirs, "files": files, "truncated": truncated}, nil
}
