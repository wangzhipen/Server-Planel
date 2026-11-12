package security

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Keeping ClamAV's signatures current without the internet: point freshclam
// at a mirror inside the network (PrivateMirror), or import .cvd/.cld files
// copied to the host (for example with the file manager), each checked to be
// a ClamAV database before it replaces the one in use.

// ErrClamAVInput marks a request the panel refuses before reaching the host.
var ErrClamAVInput = errors.New("invalid ClamAV request")

// ClamAVFile is one signature database on the host.
type ClamAVFile struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	Modified   time.Time `json:"modified"`
	Version    int       `json:"version,omitempty"`
	Signatures int       `json:"signatures,omitempty"`
	Built      string    `json:"built,omitempty"`
}

// ClamAVState is what the security center shows about a host's ClamAV.
type ClamAVState struct {
	Installed bool         `json:"installed"`
	Version   string       `json:"version,omitempty"`
	Freshclam bool         `json:"freshclam"`
	Config    string       `json:"config,omitempty"`
	Directory string       `json:"directory,omitempty"`
	Mirrors   []string     `json:"mirrors"`
	Files     []ClamAVFile `json:"files"`
}

// ClamAVOutcome is the result of a change.
type ClamAVOutcome struct {
	OK       bool     `json:"ok"`
	Message  string   `json:"message"`
	Imported []string `json:"imported,omitempty"`
	Skipped  []string `json:"skipped,omitempty"`
	Output   string   `json:"output,omitempty"`
	Backup   string   `json:"backup,omitempty"`
}

const clamavLocate = `conf=""
for f in /etc/freshclam.conf /etc/clamav/freshclam.conf /usr/local/etc/freshclam.conf; do
  if [ -f "$f" ]; then conf=$f; break; fi
done
dir=""
if [ -n "$conf" ]; then dir=$(sed -n 's/^DatabaseDirectory[[:space:]]\{1,\}//p' "$conf" | tail -n 1); fi
if [ -z "$dir" ]; then
  for d in /var/lib/clamav /var/clamav /usr/local/share/clamav; do
    if [ -d "$d" ]; then dir=$d; break; fi
  done
fi
`

const clamavStateScript = `export LC_ALL=C
if ! command -v clamscan >/dev/null 2>&1; then echo "__MISSING__"; exit 0; fi
echo "__VERSION__ $(clamscan --version 2>/dev/null)"
command -v freshclam >/dev/null 2>&1 && echo "__FRESHCLAM__ yes"
` + clamavLocate + `echo "__CONF__ $conf"
echo "__DIR__ $dir"
if [ -n "$conf" ]; then sed -n 's/^PrivateMirror[[:space:]]\{1,\}//p' "$conf" | sed 's/^/__MIRROR__ /'; fi
if [ -n "$dir" ]; then
  for f in "$dir"/*.cvd "$dir"/*.cld; do
    [ -f "$f" ] || continue
    echo "__FILE__ $(basename "$f") $(stat -c '%s %Y' "$f" 2>/dev/null)"
    echo "__HEADER__ $(basename "$f") $(head -c 120 "$f" | tr -d '\000\r\n')"
  done
fi
`

func parseClamAVState(output string) ClamAVState {
	state := ClamAVState{Mirrors: []string{}, Files: []ClamAVFile{}}
	headers := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		name, value, _ := strings.Cut(line, " ")
		value = strings.TrimSpace(value)
		switch name {
		case "__VERSION__":
			state.Installed, state.Version = true, value
		case "__FRESHCLAM__":
			state.Freshclam = true
		case "__CONF__":
			state.Config = value
		case "__DIR__":
			state.Directory = value
		case "__MIRROR__":
			if value != "" {
				state.Mirrors = append(state.Mirrors, value)
			}
		case "__FILE__":
			fields := strings.Fields(value)
			if len(fields) == 3 {
				size, _ := strconv.ParseInt(fields[1], 10, 64)
				seconds, _ := strconv.ParseInt(fields[2], 10, 64)
				state.Files = append(state.Files, ClamAVFile{Name: fields[0], Size: size, Modified: time.Unix(seconds, 0).UTC()})
			}
		case "__HEADER__":
			file, header, _ := strings.Cut(value, " ")
			headers[file] = header
		}
	}
	for index := range state.Files {
		// ClamAV-VDB:build time:version:signatures:level:md5:signature:builder:seconds
		parts := strings.Split(headers[state.Files[index].Name], ":")
		if len(parts) >= 4 && parts[0] == "ClamAV-VDB" {
			state.Files[index].Built = strings.TrimSpace(parts[1])
			state.Files[index].Version, _ = strconv.Atoi(strings.TrimSpace(parts[2]))
			state.Files[index].Signatures, _ = strconv.Atoi(strings.TrimSpace(parts[3]))
		}
	}
	return state
}

// ClamAVStatus reads a host's ClamAV version, databases and update source.
func (s *Service) ClamAVStatus(ctx context.Context, hostID string) (ClamAVState, error) {
	output, _, err := s.run(ctx, hostID, asRoot(clamavStateScript), 45*time.Second)
	if err != nil {
		return ClamAVState{}, err
	}
	return parseClamAVState(output), nil
}

var mirrorPattern = regexp.MustCompile(`^(https?://)?[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~/-]*)?$`)

// ValidClamAVMirror is a mirror address freshclam accepts: a host name or an
// http(s) URL without spaces, quotes or query strings.
func ValidClamAVMirror(value string) bool {
	return len(value) <= 200 && mirrorPattern.MatchString(value) && !strings.Contains(value, "..")
}

var offlineDirPattern = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)

const freshclamRun = `out=$(mktemp)
T=""; command -v timeout >/dev/null 2>&1 && T="timeout 300"
if $T freshclam >"$out" 2>&1; then echo "__OK__"; else echo "__NOTOK__"; fi
tail -n 8 "$out" | sed 's/^/__OUT__ /'
rm -f "$out"
`

func outcomeFrom(output string) ClamAVOutcome {
	outcome := ClamAVOutcome{}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		name, value, _ := strings.Cut(line, " ")
		switch name {
		case "__OK__":
			outcome.OK = true
		case "__OUT__":
			lines = append(lines, value)
		case "__IMPORTED__":
			outcome.Imported = append(outcome.Imported, strings.TrimSpace(value))
		case "__SKIPPED__":
			outcome.Skipped = append(outcome.Skipped, strings.TrimSpace(value))
		case "__BACKUP__":
			outcome.Backup = strings.TrimSpace(value)
		}
	}
	outcome.Output = clip(strings.Join(lines, "\n"), 2000)
	return outcome
}

// SetClamAVMirror points freshclam at a private mirror ("" goes back to the
// official servers) and tries an update through it.
func (s *Service) SetClamAVMirror(ctx context.Context, hostID, mirror string) (ClamAVOutcome, error) {
	mirror = strings.TrimSpace(mirror)
	if mirror != "" && !ValidClamAVMirror(mirror) {
		return ClamAVOutcome{}, fmt.Errorf("%w: 镜像地址只能是域名或 http(s) 地址，例如 http://10.0.0.5:8000", ErrClamAVInput)
	}
	script := `command -v freshclam >/dev/null 2>&1 || { echo "__NOFRESHCLAM__"; exit 0; }
` + clamavLocate + `[ -n "$conf" ] || { echo "__NOCONF__"; exit 0; }
cp -p "$conf" "$conf.sp-bak" && echo "__BACKUP__ $conf.sp-bak"
sed -i '/^PrivateMirror[[:space:]]/d' "$conf"
mirror=` + shellQuote(mirror) + `
if [ -n "$mirror" ]; then printf 'PrivateMirror %s\n' "$mirror" >> "$conf"; fi
` + freshclamRun
	output, _, err := s.run(ctx, hostID, asRoot(script), 6*time.Minute)
	if err != nil {
		return ClamAVOutcome{}, err
	}
	if strings.Contains(output, "__NOFRESHCLAM__") {
		return ClamAVOutcome{}, fmt.Errorf("%w: 主机上没有 freshclam，请先在软件市场安装 ClamAV", ErrClamAVInput)
	}
	if strings.Contains(output, "__NOCONF__") {
		return ClamAVOutcome{}, fmt.Errorf("%w: 找不到 freshclam.conf", ErrClamAVInput)
	}
	outcome := outcomeFrom(output)
	switch {
	case mirror == "" && outcome.OK:
		outcome.Message = "已改回官方更新源，病毒库已更新"
	case mirror == "":
		outcome.Message = "已改回官方更新源，但这次更新没有成功"
	case outcome.OK:
		outcome.Message = "已改用镜像 " + mirror + "，病毒库已更新"
	default:
		outcome.Message = "已改用镜像 " + mirror + "，但这次更新没有成功，请检查镜像地址"
	}
	return outcome, nil
}

// UpdateClamAV runs freshclam now with the configured source.
func (s *Service) UpdateClamAV(ctx context.Context, hostID string) (ClamAVOutcome, error) {
	script := `command -v freshclam >/dev/null 2>&1 || { echo "__NOFRESHCLAM__"; exit 0; }
` + freshclamRun
	output, _, err := s.run(ctx, hostID, asRoot(script), 6*time.Minute)
	if err != nil {
		return ClamAVOutcome{}, err
	}
	if strings.Contains(output, "__NOFRESHCLAM__") {
		return ClamAVOutcome{}, fmt.Errorf("%w: 主机上没有 freshclam，请先在软件市场安装 ClamAV", ErrClamAVInput)
	}
	outcome := outcomeFrom(output)
	outcome.Message = "病毒库已更新"
	if !outcome.OK {
		outcome.Message = "病毒库更新失败；没有外网时可以设置内网镜像，或导入离线病毒库文件"
	}
	return outcome, nil
}

// ImportClamAV installs the signature files found in a folder on the host.
// Every file must carry a ClamAV database header (and pass sigtool when it
// is there); a database replaces both of its forms (main.cvd and main.cld).
func (s *Service) ImportClamAV(ctx context.Context, hostID, dir string) (ClamAVOutcome, error) {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if dir == "" || !offlineDirPattern.MatchString(dir) || strings.Contains(dir, "..") {
		return ClamAVOutcome{}, fmt.Errorf("%w: 请填写主机上存放病毒库文件的绝对路径，例如 /root/clamav-offline", ErrClamAVInput)
	}
	script := `src=` + shellQuote(dir) + `
command -v clamscan >/dev/null 2>&1 || { echo "__MISSING__"; exit 0; }
[ -d "$src" ] || { echo "__NODIR__"; exit 0; }
` + clamavLocate + `[ -n "$dir" ] || { echo "__NODB__"; exit 0; }
found=0
for f in "$src"/*.cvd "$src"/*.cld "$src"/*.cud; do
  [ -f "$f" ] || continue
  found=1
  name=$(basename "$f")
  base=${name%.*}
  case "$base" in
    main|daily|bytecode|safebrowsing) ;;
    *) echo "__SKIPPED__ $name"; continue ;;
  esac
  if [ "$(head -c 11 "$f")" != "ClamAV-VDB:" ]; then echo "__SKIPPED__ $name"; continue; fi
  if command -v sigtool >/dev/null 2>&1 && ! sigtool --info "$f" >/dev/null 2>&1; then echo "__SKIPPED__ $name"; continue; fi
  cp "$f" "$dir/.sp-import.$name" || { echo "__SKIPPED__ $name"; continue; }
  chown --reference="$dir" "$dir/.sp-import.$name" 2>/dev/null
  rm -f "$dir/$base.cvd" "$dir/$base.cld" "$dir/$base.cud"
  mv "$dir/.sp-import.$name" "$dir/$name"
  echo "__IMPORTED__ $name"
done
[ "$found" = 1 ] || { echo "__EMPTY__"; exit 0; }
for svc in clamav-daemon clamd@scan clamd; do
  if systemctl is-active --quiet "$svc" 2>/dev/null; then systemctl reload-or-restart "$svc" >/dev/null 2>&1; fi
done
if clamscan --version >/dev/null 2>&1; then echo "__OK__"; fi
echo "__OUT__ $(clamscan --version 2>&1)"
`
	output, _, err := s.run(ctx, hostID, asRoot(script), 5*time.Minute)
	if err != nil {
		return ClamAVOutcome{}, err
	}
	for marker, message := range map[string]string{
		"__MISSING__": "主机上没有安装 ClamAV",
		"__NODIR__":   "主机上没有这个目录",
		"__NODB__":    "找不到 ClamAV 的病毒库目录",
		"__EMPTY__":   "目录里没有 .cvd、.cld 或 .cud 病毒库文件",
	} {
		if strings.Contains(output, marker) {
			return ClamAVOutcome{}, fmt.Errorf("%w: %s", ErrClamAVInput, message)
		}
	}
	outcome := outcomeFrom(output)
	outcome.Message = fmt.Sprintf("已导入 %d 个病毒库文件", len(outcome.Imported))
	if len(outcome.Imported) == 0 {
		outcome.OK = false
		outcome.Message = "没有导入任何文件：文件不是有效的 ClamAV 病毒库"
	}
	return outcome, nil
}
