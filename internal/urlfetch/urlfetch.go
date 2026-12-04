// Package urlfetch downloads a file from a URL straight to a host: curl (or
// wget) runs detached there, so a large download outlives one host command,
// and the panel reads its progress from the partial file.
package urlfetch

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var ErrInvalid = errors.New("invalid download")

// Problem is a mistake the operator can fix.
type Problem string

func (p Problem) Error() string { return string(p) }
func (p Problem) Unwrap() error { return ErrInvalid }

var (
	idShape   = regexp.MustCompile(`^[a-f0-9]{16}$`)
	nameShape = regexp.MustCompile(`^[^/\x00\r\n]{1,255}$`)
)

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

// Check validates a request and returns the file name to use.
func Check(rawURL, directory, name string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || len(rawURL) > 2000 || strings.ContainsAny(rawURL, "\x00\r\n ") {
		return "", Problem("网址需以 http:// 或 https:// 开头")
	}
	if !strings.HasPrefix(directory, "/") || path.Clean(directory) != directory || strings.ContainsAny(directory, "\x00\r\n") {
		return "", Problem("保存目录需为绝对路径")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = path.Base(parsed.Path)
		if unescaped, err := url.PathUnescape(name); err == nil {
			name = unescaped
		}
		if name == "" || name == "/" || name == "." {
			name = "download"
		}
	}
	if !nameShape.MatchString(name) || name == "." || name == ".." {
		return "", Problem("文件名不正确")
	}
	return name, nil
}

// lines joins shell lines.
func lines(items ...string) string { return strings.Join(items, "\n") + "\n" }

// StartScript starts the download of rawURL to directory/name, printing
// __STARTED__ or __FAILED__ <reason>. An existing file is not replaced.
func StartScript(id, rawURL, directory, name string) string {
	target := strings.TrimSuffix(directory, "/") + "/" + name
	log := "/var/tmp/sp-fetch-" + id
	vars := "T=" + quote(target) + "; U=" + quote(rawURL) + "; L=" + quote(log)
	worker := lines(
		vars,
		`if command -v curl >/dev/null 2>&1; then curl -fL --retry 2 --connect-timeout 20 -sS -o "$T.part" "$U" 2>>"$L.log"; c=$?`,
		`else wget -q -O "$T.part" "$U" 2>>"$L.log"; c=$?; fi`,
		`if [ $c -eq 0 ]; then mv -f "$T.part" "$T"; else rm -f "$T.part"; fi`,
		`echo "__EXIT__ $c" >> "$L.log"; rm -f "$0"`,
	)
	return lines(
		vars,
		"[ -d "+quote(directory)+" ] || { echo '__FAILED__ 保存目录不存在'; exit 0; }",
		`[ -e "$T" ] && { echo '__FAILED__ 目录里已有同名文件'; exit 0; }`,
		`command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 || { echo '__FAILED__ 主机上没有 curl 或 wget'; exit 0; }`,
		`( : > "$T.part" ) 2>/dev/null || { echo '__FAILED__ 没有写入保存目录的权限'; exit 0; }`,
		`S=0; command -v curl >/dev/null 2>&1 && S=$(curl -sIL --max-time 15 "$U" 2>/dev/null | tr -d '\r' | awk 'tolower($1)=="content-length:"{n=$2} END{print n+0}')`,
		`echo "${S:-0}" > "$L.total"; echo "$T" > "$L.target"; : > "$L.log"`,
		`cat > "$L.sh" <<'SP_FETCH_EOF'`,
		strings.TrimSuffix(worker, "\n"),
		`SP_FETCH_EOF`,
		`$(command -v setsid || true) nohup sh "$L.sh" >/dev/null 2>&1 </dev/null &`,
		`echo __STARTED__`,
	)
}

// StatusScript prints the progress of download id.
func StatusScript(id string) string {
	return lines(
		"L="+quote("/var/tmp/sp-fetch-"+id),
		`[ -f "$L.log" ] || { echo __GONE__; exit 0; }`,
		// The log is read first: the worker writes __EXIT__ only after the
		// file is in place, so sizes measured after an ended log are final.
		`O=$(tail -c 2000 "$L.log")`,
		`T=$(cat "$L.target" 2>/dev/null)`,
		`echo "__TOTAL__ $(cat "$L.total" 2>/dev/null || echo 0)"`,
		`if [ -f "$T.part" ]; then echo "__DONE__ $(stat -c %s "$T.part" 2>/dev/null || echo 0)"; elif [ -f "$T" ]; then echo "__DONE__ $(stat -c %s "$T" 2>/dev/null || echo 0)"; fi`,
		`printf '%s\n' "$O"`,
		// Decide on the copy just printed: the job may finish between two reads.
		`case "$(printf '%s\n' "$O" | tail -n 1)" in '__EXIT__ '*) rm -f "$L.log" "$L.total" "$L.target";; esac`,
		`exit 0`,
	)
}

// Status is a download's progress.
type Status struct {
	State  string `json:"state"` // running, done or failed
	Bytes  int64  `json:"bytes"`
	Total  int64  `json:"total"`
	Detail string `json:"detail,omitempty"`
}

// ParseStatus reads StatusScript's output.
func ParseStatus(output string) Status {
	status := Status{State: "running"}
	detail := []string{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "__GONE__":
			return Status{State: "failed", Detail: "没有找到这次下载（可能已经结束）"}
		case strings.HasPrefix(line, "__TOTAL__ "):
			status.Total, _ = strconv.ParseInt(strings.TrimPrefix(line, "__TOTAL__ "), 10, 64)
		case strings.HasPrefix(line, "__DONE__ "):
			status.Bytes, _ = strconv.ParseInt(strings.TrimPrefix(line, "__DONE__ "), 10, 64)
		case strings.HasPrefix(line, "__EXIT__ "):
			if strings.TrimPrefix(line, "__EXIT__ ") == "0" {
				status.State = "done"
			} else {
				status.State = "failed"
			}
		case line != "":
			detail = append(detail, line)
		}
	}
	status.Detail = strings.Join(detail, "\n")
	if status.State == "failed" && status.Detail == "" {
		status.Detail = "下载失败"
	}
	return status
}

// ValidID says whether id is shaped like a download id.
func ValidID(id string) bool { return idShape.MatchString(id) }

// Describe is a short line for the audit log.
func Describe(rawURL, directory, name string) string {
	return fmt.Sprintf("%s → %s/%s", rawURL, strings.TrimSuffix(directory, "/"), name)
}
