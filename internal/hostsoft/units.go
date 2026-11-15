package hostsoft

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// systemd units: read a service's unit with its dependencies and policy,
// write a whole unit (new, or a full override in /etc/systemd/system) that
// systemd-analyze has to accept, and set the restart policy and resource
// limits through a drop-in the panel owns.

var (
	unitName    = regexp.MustCompile(`^[A-Za-z0-9@._:-]{1,120}$`)
	restartSec  = regexp.MustCompile(`^\d{1,5}(ms|s|min)?$`)
	memoryLimit = regexp.MustCompile(`^(\d{1,12}[KMGT]?|\d{1,3}%)$`)
	cpuQuota    = regexp.MustCompile(`^\d{1,4}%$`)
	restartKind = map[string]bool{"": true, "no": true, "on-failure": true, "always": true, "on-abnormal": true, "on-abort": true, "on-watchdog": true, "on-success": true}
)

const (
	unitDir     = "/etc/systemd/system"
	panelDropIn = "50-server-panel.conf"
)

// serviceUnit checks a name and gives it its .service suffix.
func serviceUnit(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !unitName.MatchString(name) || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
		return "", invalid("服务名称无效")
	}
	if !strings.Contains(name, ".") || strings.HasSuffix(name, "@") {
		name += ".service"
	}
	if !strings.HasSuffix(name, ".service") {
		return "", invalid("只能编辑 .service 单元")
	}
	return name, nil
}

// Policy is what the panel's drop-in sets.
type Policy struct {
	Restart    string `json:"restart"`
	RestartSec string `json:"restartSec"`
	MemoryMax  string `json:"memoryMax"`
	CPUQuota   string `json:"cpuQuota"`
}

func (p Policy) normalize() (Policy, error) {
	p.Restart, p.RestartSec = strings.TrimSpace(p.Restart), strings.TrimSpace(p.RestartSec)
	p.MemoryMax, p.CPUQuota = strings.ToUpper(strings.TrimSpace(p.MemoryMax)), strings.TrimSpace(p.CPUQuota)
	if !restartKind[p.Restart] {
		return p, invalid("重启策略无效")
	}
	if p.RestartSec != "" && !restartSec.MatchString(p.RestartSec) {
		return p, invalid("重启间隔写成 5、5s、500ms 或 1min")
	}
	if p.MemoryMax != "" && !memoryLimit.MatchString(p.MemoryMax) {
		return p, invalid("内存上限写成 512M、2G 或 50%%")
	}
	if p.CPUQuota != "" {
		if !strings.HasSuffix(p.CPUQuota, "%") {
			p.CPUQuota += "%"
		}
		if !cpuQuota.MatchString(p.CPUQuota) || p.CPUQuota == "0%" {
			return p, invalid("CPU 上限写成百分比，如 50%% 或 200%%（两个核）")
		}
	}
	return p, nil
}

// dropIn is the drop-in for a policy; empty when it sets nothing.
func (p Policy) dropIn() string {
	lines := []string{}
	for _, item := range [][2]string{{"Restart", p.Restart}, {"RestartSec", p.RestartSec}, {"MemoryMax", p.MemoryMax}, {"CPUQuota", p.CPUQuota}} {
		if item[1] != "" {
			lines = append(lines, item[0]+"="+item[1])
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "# Managed by Server Panel: restart policy and resource limits.\n[Service]\n" + strings.Join(lines, "\n") + "\n"
}

// Unit is a service's unit as systemd sees it.
type Unit struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Exists      bool   `json:"exists"`
	LoadState   string `json:"loadState"`
	ActiveState string `json:"activeState"`
	FileState   string `json:"fileState"`
	// Override: the unit file lives in /etc/systemd/system, so saving
	// edits it in place; otherwise saving makes a full override there.
	Override bool     `json:"override"`
	Content  string   `json:"content"`
	DropIns  []string `json:"dropIns"`
	// Effective values, whoever set them.
	Restart    string `json:"restart"`
	RestartSec string `json:"restartSec"`
	MemoryMax  string `json:"memoryMax"`
	CPUQuota   string `json:"cpuQuota"`
	// Panel is the policy in the panel's drop-in.
	Panel        Policy              `json:"panel"`
	Dependencies map[string][]string `json:"dependencies"`
}

const unitScript = `command -v systemctl >/dev/null 2>&1 || { echo "__UNSUPPORTED__ 这台主机没有 systemd"; exit 0; }
U=%s
echo __PROPS__
systemctl show "$U" --no-pager -p LoadState -p ActiveState -p UnitFileState -p FragmentPath -p DropInPaths -p Restart -p RestartUSec -p MemoryMax -p MemoryLimit -p CPUQuotaPerSecUSec -p Requires -p Wants -p Requisite -p BindsTo -p After -p Before -p WantedBy -p RequiredBy -p PartOf 2>/dev/null
echo __CAT__
systemctl cat "$U" --no-pager 2>/dev/null | head -c 60000
echo
echo __PANEL__
cat %s 2>/dev/null
echo __END__`

func usecText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "infinity" {
		return ""
	}
	if number, err := strconv.ParseInt(value, 10, 64); err == nil {
		// RestartUSec is printed in microseconds on older systemd.
		if number%1000000 == 0 {
			return strconv.FormatInt(number/1000000, 10) + "s"
		}
		return strconv.FormatInt(number/1000, 10) + "ms"
	}
	return value
}

func memoryText(value string) string {
	value = strings.TrimSpace(value)
	number, err := strconv.ParseUint(value, 10, 64)
	if value == "" || value == "infinity" || err != nil || number >= 1<<60 {
		return ""
	}
	for _, unit := range []struct {
		suffix string
		size   uint64
	}{{"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10}} {
		if number%unit.size == 0 {
			return strconv.FormatUint(number/unit.size, 10) + unit.suffix
		}
	}
	return value
}

func quotaText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "infinity" {
		return ""
	}
	// CPUQuotaPerSecUSec: "500ms" per second is 50%, "2s" is 200%.
	var amount float64
	switch {
	case strings.HasSuffix(value, "ms"):
		amount, _ = strconv.ParseFloat(strings.TrimSuffix(value, "ms"), 64)
		amount /= 10
	case strings.HasSuffix(value, "s"):
		amount, _ = strconv.ParseFloat(strings.TrimSuffix(value, "s"), 64)
		amount *= 100
	default:
		return value
	}
	return strconv.FormatFloat(amount, 'f', -1, 64) + "%"
}

func parsePanelDropIn(text string) Policy {
	policy := Policy{}
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "Restart":
			policy.Restart = value
		case "RestartSec":
			policy.RestartSec = value
		case "MemoryMax":
			policy.MemoryMax = value
		case "CPUQuota":
			policy.CPUQuota = value
		}
	}
	return policy
}

func parseUnit(name, output string) Unit {
	unit := Unit{Name: name, Dependencies: map[string][]string{}, DropIns: []string{}}
	_, rest, _ := strings.Cut(output, "__PROPS__")
	props, rest, _ := strings.Cut(rest, "__CAT__")
	content, panel, _ := strings.Cut(rest, "__PANEL__")
	panel, _, _ = strings.Cut(panel, "__END__")
	values := map[string]string{}
	for _, line := range strings.Split(props, "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = value
		}
	}
	unit.LoadState, unit.ActiveState, unit.FileState = values["LoadState"], values["ActiveState"], values["UnitFileState"]
	unit.Path = values["FragmentPath"]
	unit.Exists = unit.LoadState != "" && unit.LoadState != "not-found"
	unit.Override = strings.HasPrefix(unit.Path, unitDir+"/")
	unit.Content = strings.TrimSpace(content)
	if dropIns := strings.Fields(values["DropInPaths"]); len(dropIns) > 0 {
		unit.DropIns = dropIns
	}
	unit.Restart = values["Restart"]
	unit.RestartSec = usecText(values["RestartUSec"])
	unit.MemoryMax = memoryText(values["MemoryMax"])
	if unit.MemoryMax == "" {
		unit.MemoryMax = memoryText(values["MemoryLimit"])
	}
	unit.CPUQuota = quotaText(values["CPUQuotaPerSecUSec"])
	for _, key := range []string{"Requires", "Wants", "Requisite", "BindsTo", "After", "Before", "WantedBy", "RequiredBy", "PartOf"} {
		if items := strings.Fields(values[key]); len(items) > 0 {
			if len(items) > 60 {
				items = items[:60]
			}
			unit.Dependencies[key] = items
		}
	}
	unit.Panel = parsePanelDropIn(panel)
	return unit
}

// GetUnit reads a service's unit.
func (s *Service) GetUnit(ctx context.Context, user hosts.User, hostID, name string) (Unit, error) {
	name, err := serviceUnit(name)
	if err != nil {
		return Unit{}, err
	}
	output, err := s.run(ctx, user, hostID, fmt.Sprintf(unitScript, shellQuote(name), shellQuote(unitDir+"/"+name+".d/"+panelDropIn)), 30*time.Second)
	if err != nil {
		return Unit{}, err
	}
	return parseUnit(name, output), nil
}

// UnitResult is how saving went.
type UnitResult struct {
	Path   string `json:"path"`
	Backup string `json:"backup,omitempty"`
	Check  string `json:"check,omitempty"`
	// Started: the unit was enabled and (re)started on request.
	Started bool   `json:"started"`
	Output  string `json:"output,omitempty"`
	State   string `json:"state,omitempty"`
}

// SaveUnit writes /etc/systemd/system/<name>. systemd-analyze verify has to
// accept it, or the previous file comes back (or the new one goes away).
func (s *Service) SaveUnit(ctx context.Context, user hosts.User, hostID, name, content string, start bool) (UnitResult, error) {
	name, err := serviceUnit(name)
	if err != nil {
		return UnitResult{}, err
	}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) || len(content) > 64<<10 {
		return UnitResult{}, invalid("内容含有无效字符或太长")
	}
	if !strings.Contains(content, "[Service]") {
		return UnitResult{}, invalid("单元文件需要有 [Service] 段")
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	path := unitDir + "/" + name
	F := shellQuote(path)
	output, err := s.run(ctx, user, hostID, `command -v systemctl >/dev/null 2>&1 || { echo "__UNSUPPORTED__ 这台主机没有 systemd"; exit 0; }
F=`+F+`
if [ -f "$F" ]; then B="$F.sp-bak-$(date +%Y%m%d%H%M%S)"; cp -p "$F" "$B" && echo "BACKUP $B" || echo "__FAILED__ could not back the unit up"; else echo NEW; fi`, 30*time.Second)
	if err != nil {
		return UnitResult{}, err
	}
	result := UnitResult{Path: path}
	for _, line := range strings.Split(output, "\n") {
		if backup, ok := strings.CutPrefix(strings.TrimSpace(line), "BACKUP "); ok {
			result.Backup = backup
		}
	}
	if err := s.Files.Write(ctx, user, hostID, path, []byte(content)); err != nil {
		return UnitResult{}, err
	}
	restore := `rm -f "$F"`
	if result.Backup != "" {
		restore = `cat ` + shellQuote(result.Backup) + ` > "$F"`
	}
	script := `F=` + F + `
chmod 644 "$F"
if command -v systemd-analyze >/dev/null 2>&1; then
C=$(systemd-analyze verify "$F" 2>&1)
# Other units' complaints are not this unit's problem.
E=$(printf '%s\n' "$C" | grep -F -e "$F" -e ` + shellQuote(name) + `)
printf '%s\n' "$E" | tail -n 30
if printf '%s' "$E" | grep -q -e 'Failed to' -e 'Invalid' -e 'Missing' -e 'not executable' -e 'No such file' -e 'is not absolute' -e 'bad-setting' -e 'Unknown lvalue' -e 'Unknown section' -e 'fatal error'; then
` + restore + `
systemctl daemon-reload
echo __INVALID__
exit 0
fi
fi
ls -1t "$F".sp-bak-* 2>/dev/null | tail -n +6 | xargs -r rm -f
systemctl daemon-reload
echo __SAVED__
`
	if start {
		script += `echo __START__; O=$(mktemp); systemctl enable ` + shellQuote(name) + ` >"$O" 2>&1; systemctl restart ` + shellQuote(name) + ` >>"$O" 2>&1; R=$?; tail -n 20 "$O"; rm -f "$O"; echo "__STARTED__ $R $(systemctl is-active ` + shellQuote(name) + ` 2>/dev/null)"
`
	}
	output, code, err := s.Run(ctx, user, hostID, script, 2*time.Minute)
	if err != nil {
		s.restoreUnit(ctx, user, hostID, F, restore)
		return result, err
	}
	check, started, _ := strings.Cut(output, "__START__")
	// Markers count only as whole lines: a shell that cannot parse the
	// script quotes the line it failed on, markers and all.
	if hasLine(check, "__INVALID__") {
		result.Check = strings.TrimSpace(strings.Replace(check, "__INVALID__", "", 1))
		// The browser shows a server message only up to 180 characters.
		return result, fmt.Errorf("%w: systemd 检查没通过，已恢复原文件：%s", ErrInvalid, clipRunes(result.Check, 100))
	}
	if !hasLine(check, "__SAVED__") {
		// The script stopped before the end: the new file is on disk but
		// unchecked and not loaded. Put back what was there.
		s.restoreUnit(ctx, user, hostID, F, restore)
		return result, fmt.Errorf("保存单元文件没有完成（退出码 %d），已恢复原文件：%s", code, clipRunes(check, 100))
	}
	check = strings.Replace(check, "__SAVED__", "", 1)
	result.Check = strings.TrimSpace(check)
	if started != "" {
		body, status, _ := strings.Cut(started, "__STARTED__")
		result.Output = strings.TrimSpace(body)
		fields := strings.Fields(status)
		result.Started = len(fields) > 0 && fields[0] == "0"
		if len(fields) > 1 {
			result.State = fields[1]
		}
	}
	return result, nil
}

// SavePolicy writes the panel's drop-in (or removes it when the policy is
// empty), reloads systemd and, on request, restarts the service so memory
// and CPU limits and the restart policy take effect at once.
func (s *Service) SavePolicy(ctx context.Context, user hosts.User, hostID, name string, policy Policy, restart bool) (UnitResult, error) {
	name, err := serviceUnit(name)
	if err != nil {
		return UnitResult{}, err
	}
	if policy, err = policy.normalize(); err != nil {
		return UnitResult{}, err
	}
	dir := unitDir + "/" + name + ".d"
	path := dir + "/" + panelDropIn
	body := policy.dropIn()
	script := `command -v systemctl >/dev/null 2>&1 || { echo "__UNSUPPORTED__ 这台主机没有 systemd"; exit 0; }
systemctl cat ` + shellQuote(name) + ` >/dev/null 2>&1 || { echo "__FAILED__ 找不到服务 ` + name + `"; exit 0; }
`
	if body == "" {
		script += `rm -f ` + shellQuote(path) + `; rmdir ` + shellQuote(dir) + ` 2>/dev/null
`
	} else {
		script += `mkdir -p ` + shellQuote(dir) + ` && printf '%s' ` + shellQuote(base64.StdEncoding.EncodeToString([]byte(body))) + ` | base64 -d > ` + shellQuote(path) + ` && chmod 644 ` + shellQuote(path) + ` || { echo "__FAILED__ 写入 drop-in 失败"; exit 0; }
`
	}
	script += `systemctl daemon-reload || { echo "__FAILED__ systemctl daemon-reload 失败"; exit 0; }
`
	if restart {
		script += `O=$(mktemp); systemctl restart ` + shellQuote(name) + ` >"$O" 2>&1; R=$?; tail -n 20 "$O"; rm -f "$O"; echo "__STARTED__ $R $(systemctl is-active ` + shellQuote(name) + ` 2>/dev/null)"
`
	}
	output, err := s.run(ctx, user, hostID, script, time.Minute)
	if err != nil {
		return UnitResult{}, err
	}
	result := UnitResult{Path: path}
	if body, status, ok := strings.Cut(output, "__STARTED__"); ok {
		result.Output = strings.TrimSpace(body)
		fields := strings.Fields(status)
		result.Started = len(fields) > 0 && fields[0] == "0"
		if len(fields) > 1 {
			result.State = fields[1]
		}
	}
	return result, nil
}

// DeleteUnit removes a service the administrator created as a file under
// /etc/systemd/system (as 新建守护服务 does): it is stopped and disabled, a
// copy is kept next to it, the file goes and systemd forgets it. Units a
// package installed, links (enablement, masks) and units elsewhere are
// refused, so a system service cannot be removed this way.
func (s *Service) DeleteUnit(ctx context.Context, user hosts.User, hostID, name string) (UnitResult, error) {
	name, err := serviceUnit(name)
	if err != nil {
		return UnitResult{}, err
	}
	path := unitDir + "/" + name
	N := shellQuote(name)
	output, err := s.run(ctx, user, hostID, `command -v systemctl >/dev/null 2>&1 || { echo "__UNSUPPORTED__ 这台主机没有 systemd"; exit 0; }
F=`+shellQuote(path)+`
if [ -L "$F" ] || [ ! -f "$F" ]; then echo __NOTOWN__; exit 0; fi
if { command -v dpkg >/dev/null 2>&1 && dpkg -S "$F" >/dev/null 2>&1; } || { command -v rpm >/dev/null 2>&1 && rpm -qf "$F" >/dev/null 2>&1; }; then echo __PACKAGED__; exit 0; fi
B="$F.sp-deleted-$(date +%Y%m%d%H%M%S)"
cp -p "$F" "$B" || { echo "__FAILED__ could not keep a copy of the unit"; exit 0; }
systemctl disable --now `+N+` 2>&1 | tail -n 5
rm -f "$F"
systemctl daemon-reload
systemctl reset-failed `+N+` >/dev/null 2>&1
echo "__DELETED__ $B"
`, time.Minute)
	if err != nil {
		return UnitResult{}, err
	}
	switch {
	case hasLine(output, "__NOTOWN__"):
		return UnitResult{}, invalid("只能删除 /etc/systemd/system 下自建的服务单元")
	case hasLine(output, "__PACKAGED__"):
		return UnitResult{}, invalid("这个服务由软件包安装，请用软件管理卸载")
	}
	result := UnitResult{Path: path}
	for _, line := range strings.Split(output, "\n") {
		if backup, ok := strings.CutPrefix(strings.TrimSpace(line), "__DELETED__ "); ok {
			result.Backup = backup
		} else if strings.TrimSpace(line) != "" {
			result.Output += strings.TrimSpace(line) + "\n"
		}
	}
	if result.Backup == "" {
		return UnitResult{}, fmt.Errorf("删除服务没有完成：%s", clipRunes(strings.TrimSpace(output), 100))
	}
	result.Output = strings.TrimSpace(result.Output)
	return result, nil
}

// restoreUnit puts the unit file back as it was before a save that did not
// finish: the backup, or no file for a new unit.
func (s *Service) restoreUnit(ctx context.Context, user hosts.User, hostID, quotedPath, restore string) {
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, _, _ = s.Run(restoreCtx, user, hostID, "F="+quotedPath+"\n"+restore+"\nsystemctl daemon-reload\n", 30*time.Second)
}

// hasLine reports whether the output has a line that is exactly want.
func hasLine(output, want string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

// clipRunes keeps the last limit characters of value.
func clipRunes(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > limit {
		return "…" + string(runes[len(runes)-limit:])
	}
	return string(runes)
}
