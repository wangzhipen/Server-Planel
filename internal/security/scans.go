package security

import (
	"context"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"sort"
	"strconv"
	"strings"
)

// Three checks that run as background jobs like the vulnerability check:
//
//   webshell   scans website directories for script files that contain
//              backdoor code (eval of request data, command execution from
//              request parameters, encoded payloads) and for scripts dropped
//              into upload directories
//   rkhunter   Rootkit Hunter, when installed: known rootkits, replaced
//              system commands, hidden files
//   container  Docker containers that weaken the host: privileged mode, the
//              Docker socket or host directories mounted, host network or PID
//              namespace, database ports published to everyone (published
//              ports bypass the host firewall), an unauthenticated Docker
//              API; and, when Trivy is installed, high and critical
//              vulnerabilities in the running images

// --- webshell ---------------------------------------------------------------

// webshellRules are grep -E patterns over script files. Each says what it
// matched; none of this proves a file is malicious, it says it must be read.
var webshellRules = []struct {
	ID, Pattern, Title string
	Severity           Severity
}{
	{"request-eval", `(eval|assert)[[:space:]]*\([[:space:]]*(@?\$_(POST|GET|REQUEST|COOKIE)|stripslashes[[:space:]]*\([[:space:]]*\$_(POST|GET|REQUEST))`, "执行请求参数中的代码（一句话木马特征）", Critical},
	{"request-exec", `(system|passthru|shell_exec|exec|popen|proc_open|pcntl_exec)[[:space:]]*\([[:space:]]*@?\$_(POST|GET|REQUEST|COOKIE)`, "把请求参数当作系统命令执行", Critical},
	{"request-call", `\$_(POST|GET|REQUEST|COOKIE)\[[^]]{1,40}\][[:space:]]*\(`, "把请求参数当作函数名调用", High},
	{"encoded-eval", `eval[[:space:]]*\([[:space:]]*(base64_decode|gzinflate|gzuncompress|gzdecode|str_rot13|strrev|hex2bin)[[:space:]]*\(`, "执行经过编码隐藏的代码", High},
	{"preg-e", `preg_replace[[:space:]]*\([[:space:]]*['"][^'"]{0,80}/[a-zA-Z]*e[a-zA-Z]*['"]`, "preg_replace /e 修饰符执行代码", High},
	{"known-shell", `(c99shell|r57shell|b374k|WSO [0-9]|FilesMan|IndoXploit|AnonymousFox|\$password=.{0,4}md5\(.{0,40}\$_POST)`, "已知 Webshell 的特征字符串", Critical},
	{"jsp-exec", `Runtime\.getRuntime\(\)\.exec\([^)]{0,60}request\.getParameter|new[[:space:]]+ProcessBuilder\([^)]{0,60}request\.getParameter`, "JSP 中把请求参数当作命令执行", Critical},
	{"jsp-loader", `defineClass[[:space:]]*\([^)]{0,80}(Base64|decode)`, "JSP 动态加载加密类（冰蝎/哥斯拉类 Webshell 特征）", Critical},
	{"asp-eval", `(eval|execute)[[:space:]]*\(?[[:space:]]*request[[:space:]]*[(.]`, "ASP 执行请求参数中的代码", Critical},
}

func webshellJobBody() string {
	var rules strings.Builder
	for _, rule := range webshellRules {
		fmt.Fprintf(&rules, "%s\t%s\n", rule.ID, rule.Pattern)
	}
	return `SP_SCAN_LOW=""; command -v nice >/dev/null 2>&1 && SP_SCAN_LOW="nice -n 19"; command -v ionice >/dev/null 2>&1 && SP_SCAN_LOW="ionice -c3 $SP_SCAN_LOW"
R=$(mktemp); cat > "$R" <<'__RULES__'
` + rules.String() + `__RULES__
{
  nginx -T 2>/dev/null | awk '$1=="root" {s=$0; sub(/^[[:space:]]*root[[:space:]]+/,"",s); sub(/;[[:space:]]*(#.*)?$/,"",s); gsub(/^["'\'']|["'\'']$/,"",s); print s}'
  grep -rhiE '^[[:space:]]*DocumentRoot' /etc/httpd /etc/apache2 2>/dev/null | awk '{s=$0; sub(/^[[:space:]]*DocumentRoot[[:space:]]+/,"",s); gsub(/^["]|["][[:space:]]*$/,"",s); print s}'
  for d in /var/www /www/wwwroot /usr/share/nginx/html /home/*/public_html /srv/www /data/www; do [ -d "$d" ] && echo "$d"; done
  [ -d /var/lib/server-panel/security/tamper ] && cat /var/lib/server-panel/security/tamper/*/root 2>/dev/null
} | sed 's#/*$##' | grep -E '^/.+' | grep -vE '^/(etc|usr/(bin|sbin|lib)|bin|sbin|lib|proc|sys|dev|boot|run)(/|$)' | sort -u | while IFS= read -r d; do [ -d "$d" ] && printf '%s\n' "$d"; done > "$R.roots"
trap 'rm -f "$R" "$R".*' EXIT HUP INT TERM
MAX_FILES=50000
while IFS= read -r d; do printf 'ROOT\t%s\n' "$d"; done < "$R.roots"
# Keep pathnames intact; never pass an empty root list to find (which scans cwd).
# Enumeration is bounded too, not only matching. One extra row detects truncation.
while IFS= read -r d; do
  $SP_SCAN_LOW find "$d" -xdev -type f \( -iname '*.php' -o -iname '*.php[3-7]' -o -iname '*.phtml' -o -iname '*.inc' -o -iname '*.jsp' -o -iname '*.jspx' -o -iname '*.asp' -o -iname '*.aspx' -o -iname '*.ashx' \) -printf '%s\t%p\n' 2>> "$R.errors"
done < "$R.roots" | head -n "$((MAX_FILES + 1))" > "$R.candidates"
awk -v max="$MAX_FILES" 'NR<=max && $1<3145728 {sub(/^[0-9]+\t/,"");print}' "$R.candidates" | sort -u > "$R.files"
LARGE=$(awk -v max="$MAX_FILES" 'NR<=max && $1>=3145728 {n++} END{print n+0}' "$R.candidates")
TOTAL=$(wc -l < "$R.candidates"); CAPPED=0; [ "$TOTAL" -le "$MAX_FILES" ] || CAPPED=1
printf 'FILES\t%s\n' "$(wc -l < "$R.files")"
MATCH_CAPPED=0
while IFS="$(printf '\t')" read -r id pat; do
  tr '\n' '\0' < "$R.files" | xargs -0 -r $SP_SCAN_LOW grep -lIE -- "$pat" 2>/dev/null | head -n 101 > "$R.matches"
  [ "$(wc -l < "$R.matches")" -le 100 ] || MATCH_CAPPED=1
  head -n 100 "$R.matches" | while IFS= read -r f; do
    printf 'W\t%s\t%s\t%s\t%s\n' "$id" "$(stat -c '%s' "$f" 2>/dev/null)" "$(stat -c '%Y' "$f" 2>/dev/null)" "$f"
  done
done < "$R"
grep -E '/(uploads?|upfiles?|upload_files|attachments?|attachment_files)/' "$R.files" | grep -iE '\.(php[0-9]?|phtml|jspx?|aspx?|ashx)$' | head -n 101 > "$R.matches"
[ "$(wc -l < "$R.matches")" -le 100 ] || MATCH_CAPPED=1
head -n 100 "$R.matches" | while IFS= read -r f; do
  printf 'W\tupload-script\t%s\t%s\t%s\n' "$(stat -c '%s' "$f" 2>/dev/null)" "$(stat -c '%Y' "$f" 2>/dev/null)" "$f"
done
ERRORS=0; [ ! -s "$R.errors" ] || ERRORS=1
printf 'COVERAGE\t%s\t%s\t%s\t%s\n' "$LARGE" "$CAPPED" "$MATCH_CAPPED" "$ERRORS"
echo __END__
`
}

// WebshellFinding is one suspicious file.
type WebshellFinding struct {
	Path     string   `json:"path"`
	Rules    []string `json:"rules"`
	Size     int64    `json:"size"`
	Modified int64    `json:"modified"`
	Severity Severity `json:"severity"`
}

type WebshellReport struct {
	Roots         []string          `json:"roots"`
	Files         int               `json:"files"`
	Findings      []WebshellFinding `json:"findings"`
	Note          string            `json:"note"`
	Incomplete    bool              `json:"incomplete"`
	SkippedLarge  int               `json:"skippedLarge"`
	FileLimit     bool              `json:"fileLimit"`
	MatchLimit    bool              `json:"matchLimit"`
	ReadErrors    bool              `json:"readErrors"`
	CoverageKnown bool              `json:"coverageKnown"`
}

const webshellNote = "按特征匹配网站目录中的脚本文件；命中说明文件含有危险写法，需要人工确认，正常程序偶尔也会命中（如安装器、调试工具）。"

func webshellRule(id string) (string, Severity) {
	if id == "upload-script" {
		return "上传目录中出现可执行脚本", Medium
	}
	for _, rule := range webshellRules {
		if rule.ID == id {
			return rule.Title, rule.Severity
		}
	}
	return id, Low
}

func parseWebshell(output string) (WebshellReport, bool) {
	report := WebshellReport{Roots: []string{}, Findings: []WebshellFinding{}, Note: webshellNote}
	if !strings.Contains(output, "__END__") {
		return report, false
	}
	byPath := map[string]*WebshellFinding{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		switch {
		case fields[0] == "ROOT" && len(fields) > 1:
			for _, root := range fields[1:] {
				if root = strings.TrimSpace(root); root != "" {
					report.Roots = append(report.Roots, root)
				}
			}
		case fields[0] == "COVERAGE" && len(fields) == 5:
			report.CoverageKnown = true
			report.SkippedLarge, _ = strconv.Atoi(fields[1])
			report.FileLimit, report.MatchLimit, report.ReadErrors = fields[2] == "1", fields[3] == "1", fields[4] == "1"
		case fields[0] == "FILES" && len(fields) > 1:
			report.Files, _ = strconv.Atoi(strings.TrimSpace(fields[1]))
		case fields[0] == "W" && len(fields) >= 5 && strings.HasPrefix(fields[4], "/"):
			path := strings.Join(fields[4:], "\t")
			item := byPath[path]
			if item == nil {
				item = &WebshellFinding{Path: path, Rules: []string{}, Severity: Low}
				item.Size, _ = strconv.ParseInt(fields[2], 10, 64)
				item.Modified, _ = strconv.ParseInt(fields[3], 10, 64)
				byPath[path] = item
			}
			title, severity := webshellRule(fields[1])
			item.Rules = append(item.Rules, title)
			if severity.rank() > item.Severity.rank() {
				item.Severity = severity
			}
		}
	}
	for _, item := range byPath {
		// A script in an upload directory that also matches a code pattern
		// is worse than either alone.
		if len(item.Rules) > 1 && item.Severity == High {
			item.Severity = Critical
		}
		report.Findings = append(report.Findings, *item)
	}
	sort.Slice(report.Findings, func(i, j int) bool {
		if report.Findings[i].Severity.rank() != report.Findings[j].Severity.rank() {
			return report.Findings[i].Severity.rank() > report.Findings[j].Severity.rank()
		}
		return report.Findings[i].Path < report.Findings[j].Path
	})
	report.Incomplete = !report.CoverageKnown || len(report.Roots) == 0 || report.SkippedLarge > 0 || report.FileLimit || report.MatchLimit || report.ReadErrors
	report.Note += " 扫描每次最多枚举50000个候选脚本，仅检查小于3MiB的文件，每条规则最多返回100个命中。"
	if report.Incomplete {
		report.Note += " 本次扫描未完整覆盖，不能据此确认没有威胁；请按目录拆分复查跳过的文件。"
	}
	return report, true
}

func webshellEvents(hostID string, report WebshellReport) []Event {
	events := []Event{}
	for _, item := range report.Findings {
		events = append(events, Event{Category: CategoryMalware, Rule: "webshell.file", Severity: item.Severity, HostID: hostID,
			Fingerprint: "webshell|" + hostID + "|" + item.Path, Title: "可疑 Webshell 文件：" + item.Path,
			Detail:   fmt.Sprintf("%s：%s。请打开文件确认；确认是后门后可在此「隔离」该文件（可恢复），并检查它是怎么出现的（上传漏洞、弱口令、被入侵的插件）。%s", item.Path, strings.Join(item.Rules, "；"), webshellNote),
			Evidence: map[string]string{"method": "signature", "path": item.Path, "size": strconv.FormatInt(item.Size, 10), "modified": strconv.FormatInt(item.Modified, 10)}})
	}
	return events
}

// --- rkhunter ---------------------------------------------------------------

const rkhunterJobBody = hostlimit.Prefix + `command -v rkhunter >/dev/null 2>&1 || { echo "__MISSING__ rkhunter"; exit 3; }
# Judge file properties against the package database where there is one, so
# files replaced by yum/apt updates are not reported as tampered.
PM=NONE
if command -v rpm >/dev/null 2>&1 && rpm -qf /bin/sh >/dev/null 2>&1; then PM=RPM
elif command -v dpkg >/dev/null 2>&1 && dpkg -S /bin/sh >/dev/null 2>&1; then PM=DPKG; fi
M=/var/lib/rkhunter/db/.server-panel-pkgmgr
# The first run (or a change of mode) records the current file properties to compare against.
if [ ! -s /var/lib/rkhunter/db/rkhunter.dat ] || [ "$(cat "$M" 2>/dev/null)" != "$PM" ]; then
  $SPL rkhunter --propupd --nocolors --pkgmgr "$PM" >/dev/null 2>&1 && echo "$PM" > "$M"
fi
echo __REPORT__
$SPL rkhunter --check --sk --nocolors --rwo --noappend-log --pkgmgr "$PM" 2>&1 | head -n 400
echo __END__
`

// rkhunterNoise are warnings that are normal on common distributions.
var rkhunterNoise = []string{
	"has been replaced by a script", // egrep / fgrep / which on RHEL
	"/etc/.updated", "/etc/.java", "/dev/.udev", "/etc/.pwd.lock", "/dev/.initramfs", "/dev/shm/PostgreSQL",
	"Checking if SSH root access is allowed", "Checking for a running system logging daemon", "Checking for preloaded libraries",
	"SSH configuration option 'PermitRootLogin'", "The SSH and rkhunter configuration options should be the same",
	// First run: rkhunter has no saved copy yet to compare against.
	// systemd-resolved keeps the file it replaced.
	"Hidden file found: /etc/.resolv.conf.systemd-resolved.bak",
	"no copy of the passwd file exists", "no copy of the group file exists",
}

type RkhunterWarning struct {
	Text     string   `json:"text"`
	Severity Severity `json:"severity"`
}

type RkhunterReport struct {
	Warnings      []RkhunterWarning `json:"warnings"`
	Ignored       int               `json:"ignored"`
	Note          string            `json:"note"`
	Incomplete    bool              `json:"incomplete"`
	SkippedLarge  int               `json:"skippedLarge"`
	FileLimit     bool              `json:"fileLimit"`
	MatchLimit    bool              `json:"matchLimit"`
	ReadErrors    bool              `json:"readErrors"`
	CoverageKnown bool              `json:"coverageKnown"`
}

func parseRkhunter(output string) (RkhunterReport, bool) {
	report := RkhunterReport{Warnings: []RkhunterWarning{}, Note: "Rootkit Hunter 的结果；首次运行会把当前文件属性记为基准，之后的变化才会告警。"}
	start := strings.Index(output, "__REPORT__")
	if start < 0 || !strings.Contains(output, "__END__") {
		return report, false
	}
	var current []string
	flush := func() {
		if len(current) == 0 {
			return
		}
		text := strings.Join(current, " ")
		current = nil
		for _, noise := range rkhunterNoise {
			if strings.Contains(text, noise) {
				report.Ignored++
				return
			}
		}
		severity := Medium
		lower := strings.ToLower(text)
		switch {
		case strings.Contains(lower, "rootkit") || strings.Contains(lower, "possible") && strings.Contains(lower, "found"):
			severity = Critical
		case strings.Contains(lower, "file properties have changed") || strings.Contains(lower, "hidden"):
			severity = High
		}
		report.Warnings = append(report.Warnings, RkhunterWarning{Text: clip(text, 400), Severity: severity})
	}
	for _, line := range strings.Split(strings.ReplaceAll(output[start:], "\r", ""), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "Warning:"):
			flush()
			current = []string{strings.TrimSpace(strings.TrimPrefix(trimmed, "Warning:"))}
		case trimmed == "__END__":
			flush()
		case current != nil && trimmed != "" && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")):
			current = append(current, trimmed)
		default:
			flush()
		}
	}
	flush()
	return report, true
}

func rkhunterEvents(hostID string, report RkhunterReport) []Event {
	events := []Event{}
	// A package update changes dozens of files at once: that is one event.
	changed := []string{}
	for _, warning := range report.Warnings {
		if strings.Contains(warning.Text, "file properties have changed") {
			changed = append(changed, strings.TrimSpace(strings.TrimPrefix(warning.Text, "The file properties have changed:")))
		}
	}
	if len(changed) > 3 {
		events = append(events, Event{Category: CategoryMalware, Rule: "rkhunter.warning", Severity: High, HostID: hostID,
			Fingerprint: "rkhunter|" + hostID + "|file-properties", Title: fmt.Sprintf("Rootkit 检查告警：%d 个系统文件的属性发生变化", len(changed)),
			Detail:   "一次有很多文件变化通常是软件更新造成的：先核对更新时间，确认后在主机上运行 rkhunter --propupd 更新基准；没有更新过软件则要排查。文件：" + clip(strings.Join(changed, "； "), 1500),
			Evidence: map[string]string{"method": "rkhunter"}})
	}
	for _, warning := range report.Warnings {
		if len(changed) > 3 && strings.Contains(warning.Text, "file properties have changed") {
			continue
		}
		events = append(events, Event{Category: CategoryMalware, Rule: "rkhunter.warning", Severity: warning.Severity, HostID: hostID,
			Fingerprint: "rkhunter|" + hostID + "|" + clip(warning.Text, 160), Title: "Rootkit 检查告警：" + clip(warning.Text, 80),
			Detail:   warning.Text + "。如果确认是软件更新等正常变化，在主机上运行 rkhunter --propupd 更新基准。",
			Evidence: map[string]string{"method": "rkhunter"}})
	}
	return events
}

// --- containers -------------------------------------------------------------

const containerJobBody = hostlimit.Prefix + `command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1 || { echo NODOCKER; echo __END__; exit 0; }
docker ps -q 2>/dev/null | head -n 200 | while read -r id; do
  docker inspect --format '{{.Name}}	{{.Config.Image}}	{{.HostConfig.Privileged}}	{{.HostConfig.NetworkMode}}	{{.HostConfig.PidMode}}	{{.Config.User}}	{{range .Mounts}}{{.Source}}>{{.Destination}},{{end}}	{{range $p, $b := .HostConfig.PortBindings}}{{range $b}}{{.HostIp}}|{{.HostPort}}|{{$p}},{{end}}{{end}}	{{.HostConfig.CapAdd}}' "$id" 2>/dev/null | sed 's/^/C\t/'
done
ss -tlnp 2>/dev/null | awk '$4 ~ /:(2375|2376)$/ {print "API\t"$4}'
if command -v trivy >/dev/null 2>&1; then
  echo TRIVY
  C=$(mktemp); trap 'rm -f "$C" "$C".*' EXIT HUP INT TERM
  docker ps --format '{{.Image}}' 2>/dev/null | sort -u | head -n 11 > "$C.images"
  [ "$(wc -l < "$C.images")" -le 10 ] || echo TRIVY_LIMIT
  head -n 10 "$C.images" | while IFS= read -r img; do
    if $SPL trivy image --timeout 2m --quiet --no-progress --severity HIGH,CRITICAL --format template --template '{{range .}}{{range .Vulnerabilities}}{{.VulnerabilityID}}|{{.PkgName}}|{{.InstalledVersion}}|{{.FixedVersion}}|{{.Severity}}{{"\n"}}{{end}}{{end}}' "$img" > "$C.result" 2> "$C.error"; then
      [ "$(wc -l < "$C.result")" -le 500 ] || echo TRIVY_LIMIT
      head -n 500 "$C.result" | while IFS= read -r finding; do printf 'V\t%s\t%s\n' "$img" "$finding"; done
    else
      printf 'TRIVY_ERROR\t%s\n' "$img"
    fi
  done
  echo TRIVY_FINISHED
fi
echo __END__
`

type ContainerInfo struct {
	Name     string   `json:"name"`
	Image    string   `json:"image"`
	Problems []string `json:"problems"`
}

type ImageVulns struct {
	Image    string   `json:"image"`
	Critical int      `json:"critical"`
	High     int      `json:"high"`
	Fixable  int      `json:"fixable"`
	Samples  []string `json:"samples"`
}

type ContainerReport struct {
	Docker        bool            `json:"docker"`
	Trivy         bool            `json:"trivy"`
	TrivyComplete bool            `json:"trivyComplete"`
	Incomplete    bool            `json:"incomplete"`
	Containers    []ContainerInfo `json:"containers"`
	Images        []ImageVulns    `json:"images"`
	Findings      []VulnFinding   `json:"findings"`
	Note          string          `json:"note"`
}

var exposedDataPorts = map[string]string{"3306/tcp": "MySQL", "5432/tcp": "PostgreSQL", "6379/tcp": "Redis", "27017/tcp": "MongoDB", "9200/tcp": "Elasticsearch", "11211/tcp": "Memcached", "5984/tcp": "CouchDB", "2379/tcp": "etcd"}

func parseContainers(output string) (ContainerReport, bool) {
	report := ContainerReport{Containers: []ContainerInfo{}, Images: []ImageVulns{}, Findings: []VulnFinding{}, Note: "只检查正在运行的容器；镜像漏洞需要主机安装 Trivy。Docker 发布的端口绕过主机防火墙，对外发布即对公网开放。"}
	if !strings.Contains(output, "__END__") {
		return report, false
	}
	if strings.Contains(output, "NODOCKER") {
		return report, true
	}
	report.Docker = true
	images := map[string]*ImageVulns{}
	add := func(key string, severity Severity, title, detail string) {
		report.Findings = append(report.Findings, VulnFinding{Key: key, Severity: severity, Method: MethodConfig, Title: title, Detail: detail})
	}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		switch {
		case line == "TRIVY":
			report.Trivy = true
		case line == "TRIVY_FINISHED":
			report.TrivyComplete = true
		case line == "TRIVY_LIMIT" || strings.HasPrefix(line, "TRIVY_ERROR\t"):
			report.Incomplete = true
		case fields[0] == "API" && len(fields) > 1:
			add("ctr.api|"+fields[1], Critical, "Docker 远程 API 端口在监听："+fields[1],
				"2375/2376 是 Docker 的远程管理接口，未加 TLS 认证时任何能访问该端口的人都能控制所有容器并拿到主机 root。若不需要，请关闭 -H tcp:// 监听。")
		case fields[0] == "C" && len(fields) >= 10:
			name, image := strings.TrimPrefix(fields[1], "/"), fields[2]
			info := ContainerInfo{Name: name, Image: image, Problems: []string{}}
			problem := func(key string, severity Severity, title, detail string) {
				info.Problems = append(info.Problems, title)
				add("ctr."+key+"|"+name, severity, "容器 "+name+"："+title, detail)
			}
			if fields[3] == "true" {
				problem("privileged", Critical, "以特权模式运行", "--privileged 让容器拥有主机的全部设备和内核能力，容器被攻破就等于主机被攻破。请去掉 --privileged，只授予需要的能力。")
			}
			if fields[4] == "host" {
				problem("hostnet", Medium, "使用主机网络", "--network host 让容器直接监听主机网卡上的端口，不受端口映射控制。")
			}
			if fields[5] == "host" {
				problem("hostpid", High, "共享主机进程空间", "--pid host 让容器能看到并影响主机上的所有进程。")
			}
			for _, mount := range strings.Split(fields[7], ",") {
				source, destination, ok := strings.Cut(mount, ">")
				if !ok {
					continue
				}
				switch {
				case strings.HasSuffix(source, "docker.sock"):
					problem("dockersock", Critical, "挂载了 Docker 套接字", "容器内可以通过 "+source+" 控制 Docker，进而以 root 身份接管主机。除非是可信的管理工具，否则请去掉该挂载。")
				case source == "/" || source == "/etc" || source == "/root" || source == "/boot" || strings.HasPrefix(source, "/etc/") && strings.Contains(source, "shadow"):
					problem("hostmount|"+source, High, "挂载了主机关键目录 "+source, "主机目录 "+source+" 挂载到容器的 "+destination+"，容器内的进程可以读写主机系统文件。")
				}
			}
			for _, binding := range strings.Split(fields[8], ",") {
				parts := strings.Split(binding, "|")
				if len(parts) != 3 {
					continue
				}
				hostIP, hostPort, containerPort := parts[0], parts[1], parts[2]
				if service, ok := exposedDataPorts[containerPort]; ok && (hostIP == "" || hostIP == "0.0.0.0" || hostIP == "::") {
					problem("dataport|"+hostPort, High, service+" 端口 "+hostPort+" 对外发布", "Docker 发布的端口绕过主机防火墙规则，"+service+" 现在对所有来源开放。若只给本机程序用，请改为 -p 127.0.0.1:"+hostPort+":"+strings.TrimSuffix(containerPort, "/tcp")+"。")
				}
			}
			caps := strings.Trim(fields[9], "[]")
			if strings.Contains(caps, "SYS_ADMIN") || strings.Contains(caps, "ALL") {
				problem("caps", High, "授予了 "+caps+" 能力", "SYS_ADMIN / ALL 能力几乎等同于特权模式。")
			}
			if len(info.Problems) > 0 {
				report.Containers = append(report.Containers, info)
			}
		case fields[0] == "V" && len(fields) >= 3:
			parts := strings.Split(fields[2], "|")
			if len(parts) != 5 {
				continue
			}
			item := images[fields[1]]
			if item == nil {
				item = &ImageVulns{Image: fields[1], Samples: []string{}}
				images[fields[1]] = item
			}
			if parts[4] == "CRITICAL" {
				item.Critical++
			} else {
				item.High++
			}
			if parts[3] != "" {
				item.Fixable++
			}
			if len(item.Samples) < 5 {
				item.Samples = append(item.Samples, fmt.Sprintf("%s %s %s→%s", parts[0], parts[1], parts[2], firstNonEmpty(parts[3], "无修复")))
			}
		}
	}
	for _, item := range images {
		report.Images = append(report.Images, *item)
		severity := High
		if item.Critical > 0 {
			severity = Critical
		}
		add("ctr.image|"+item.Image, severity, fmt.Sprintf("镜像 %s 有 %d 个严重、%d 个高危漏洞", item.Image, item.Critical, item.High),
			fmt.Sprintf("其中 %d 个已有修复版本，更新镜像并重建容器即可修复。示例：%s。（Trivy 扫描）", item.Fixable, strings.Join(item.Samples, "；")))
	}
	report.TrivyComplete = report.Trivy && report.TrivyComplete && !report.Incomplete
	if report.Trivy && !report.TrivyComplete {
		report.Incomplete = true
		report.Note += " 镜像漏洞扫描未完整完成，请检查 Trivy 日志、漏洞库下载和镜像访问后重试。"
	}
	sort.Slice(report.Images, func(i, j int) bool { return report.Images[i].Critical > report.Images[j].Critical })
	return report, true
}

func containerEvents(hostID string, report ContainerReport) []Event {
	events := []Event{}
	for _, finding := range report.Findings {
		category := CategoryBaseline
		if strings.HasPrefix(finding.Key, "ctr.image") {
			category = CategoryVulnerability
		} else if strings.HasPrefix(finding.Key, "ctr.api") || strings.HasPrefix(finding.Key, "ctr.dataport") {
			category = CategoryExposure
		}
		events = append(events, Event{Category: category, Rule: strings.SplitN(finding.Key, "|", 2)[0], Severity: finding.Severity, HostID: hostID,
			Fingerprint: "ctr|" + hostID + "|" + finding.Key, Title: finding.Title, Detail: finding.Detail, Evidence: map[string]string{"method": finding.Method}})
	}
	return events
}

func containerSummary(report ContainerReport) map[string]int {
	return map[string]int{"containers": len(report.Containers), "findings": len(report.Findings), "images": len(report.Images)}
}

func (s *Service) recordContainerResults(ctx context.Context, hostID string, report ContainerReport) error {
	prefix := "ctr|" + hostID + "|"
	still := map[string]bool{}
	if !report.TrivyComplete {
		previous, err := s.Store.OpenFingerprints(ctx, prefix+"ctr.image|")
		if err != nil {
			return err
		}
		for _, fp := range previous {
			still[fp] = true
		}
	}
	for _, event := range containerEvents(hostID, report) {
		still[event.Fingerprint] = true
		if _, _, err := s.Record(ctx, event); err != nil {
			return err
		}
	}
	if !report.Docker {
		return nil
	} // an unavailable daemon cannot prove old risks gone
	_, err := s.Store.ResolveMissing(ctx, prefix, still, s.now())
	return err
}
