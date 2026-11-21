package aitools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Reading a server the way a developer joining a project would (AG3 §3.6):
// server_inspect takes stock of the system in one pass; server_app_map
// follows one site from its domain to the code that answers it (nginx server
// → upstream port → listening process → working directory, systemd unit or
// container → code directory). Both only read.

var inspectSections = []string{"os", "resources", "services", "ports", "processes", "web", "docker", "cron", "runtimes", "firewall"}

// inspectScripts print one section each. POSIX sh, no literal tabs.
var inspectScripts = map[string]string{
	"os":        `. /etc/os-release 2>/dev/null; echo "${PRETTY_NAME:-unknown}"; uname -srm; echo "hostname $(hostname 2>/dev/null)"; uptime 2>/dev/null`,
	"resources": `echo "cpus $(nproc 2>/dev/null)"; free -m 2>/dev/null | head -n 3; df -hT -x tmpfs -x devtmpfs -x overlay -x squashfs 2>/dev/null | head -n 20`,
	"services":  `systemctl list-units --type=service --state=running --no-legend --no-pager 2>/dev/null | awk '{print $1}' | head -n 80; echo "-- failed"; systemctl list-units --type=service --state=failed --no-legend --no-pager 2>/dev/null | awk '{print $1, $2}' | head -n 20`,
	"ports":     `ss -ltnp 2>/dev/null | tail -n +2 | head -n 60 | while read -r st rq sq local peer proc; do pid=$(printf '%s' "$proc" | sed -n 's/.*pid=\([0-9]*\).*/\1/p'); name=$(printf '%s' "$proc" | sed -n 's/^users:(("\([^"]*\)".*/\1/p'); cwd=""; [ -n "$pid" ] && cwd=$(readlink "/proc/$pid/cwd" 2>/dev/null); echo "$local $name pid=$pid cwd=$cwd"; done`,
	"processes": `ps -eo pid,user,%cpu,%mem,etime,args --sort=-%mem 2>/dev/null | head -n 16 | cut -c1-220`,
	"web":       `if command -v nginx >/dev/null 2>&1; then nginx -T 2>/dev/null | grep -E '^# configuration file |^[[:space:]]*(server_name|listen|root|proxy_pass)[[:space:]]' | sed 's/^[[:space:]]*//' | head -n 200; fi; if command -v apachectl >/dev/null 2>&1; then apachectl -S 2>/dev/null | head -n 40; fi; if command -v caddy >/dev/null 2>&1; then echo "caddy $(caddy version 2>/dev/null)"; fi`,
	"docker":    `if command -v docker >/dev/null 2>&1; then docker ps --format '{{.Names}} | {{.Image}} | {{.Status}} | {{.Ports}}' 2>/dev/null | head -n 40; docker compose ls 2>/dev/null | head -n 20; else echo 'docker not installed'; fi`,
	"cron":      `crontab -l 2>/dev/null | grep -v '^#' | grep -v '^$' | head -n 30; for f in /etc/cron.d/*; do [ -f "$f" ] && grep -v '^#' "$f" | grep -v '^$' | sed "s|^|$f: |" | head -n 10; done 2>/dev/null | head -n 60`,
	"runtimes":  `for c in node npm pnpm python3 php ruby dotnet git docker pm2 caddy; do command -v "$c" >/dev/null 2>&1 && echo "$c: $("$c" --version 2>&1 | head -n 1)"; done; command -v go >/dev/null 2>&1 && echo "go: $(go version 2>&1)"; command -v java >/dev/null 2>&1 && echo "java: $(java -version 2>&1 | head -n 1)"; command -v nginx >/dev/null 2>&1 && echo "nginx: $(nginx -v 2>&1)"; command -v mysql >/dev/null 2>&1 && echo "mysql: $(mysql --version 2>&1)"; command -v psql >/dev/null 2>&1 && echo "psql: $(psql --version 2>&1)"; command -v redis-server >/dev/null 2>&1 && echo "redis: $(redis-server --version 2>&1)"; true`,
	"firewall":  `if command -v ufw >/dev/null 2>&1; then ufw status 2>/dev/null | head -n 30; fi; if command -v firewall-cmd >/dev/null 2>&1; then firewall-cmd --list-all 2>/dev/null | head -n 30; fi; true`,
}

func (d *Deps) serverTools() []ai.LocalTool {
	if !d.definitions && d.Exec == nil {
		return nil
	}
	return []ai.LocalTool{
		{Name: "server_inspect", ReadOnly: true, Description: "一次盘点一台 Linux 主机：系统与内核、CPU/内存/磁盘、运行中和失败的服务、监听端口（进程与工作目录）、占内存最多的进程、nginx/apache 站点（域名、端口、目录、反代）、Docker 容器、定时任务、已装的运行时版本、防火墙。接手一台服务器或部署前先调用；可用 sections 只看其中几段。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "sections": map[string]any{"type": "array", "description": "只看这些段，默认全部：" + strings.Join(inspectSections, "、"), "items": map[string]any{"type": "string", "enum": inspectSections}}}), Run: d.serverInspect},
		{Name: "server_app_map", ReadOnly: true, Description: "查清线上一个站点或端口背后是哪份代码在跑：域名 → nginx server（目录 / 反代端口）→ 监听进程 → 工作目录、systemd 单元或 Docker 容器 → 代码目录与 git 仓库。给 domain 或 port 其一。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "domain": str("域名，如 shop.example.com"), "port": integer("端口，如 3000")}), Run: d.serverAppMap},
	}
}

func (d *Deps) serverInspect(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if err := d.linuxHostForAIRead(ctx, call, hostID); err != nil {
		return nil, err
	}
	wanted := inspectSections
	if raw, ok := call.Arguments["sections"].([]any); ok && len(raw) > 0 {
		wanted = nil
		for _, item := range raw {
			if name, _ := item.(string); inspectScripts[name] != "" {
				wanted = append(wanted, name)
			}
		}
		if len(wanted) == 0 {
			return nil, errors.New("sections 不合法")
		}
	}
	var script strings.Builder
	script.WriteString("export LC_ALL=C\n")
	for _, name := range wanted {
		fmt.Fprintf(&script, "echo '== %s'\n( %s ) 2>/dev/null\n", strings.ToUpper(name), inspectScripts[name])
	}
	result, err := d.Exec.RunRoot(ctx, d.user(call), hostID, script.String(), 90*time.Second)
	if err != nil {
		return nil, err
	}
	sections := splitSections(result.Output)
	out := map[string]any{"hostId": hostID}
	for _, name := range wanted {
		text := maskSecrets(sections[strings.ToUpper(name)])
		out[name] = truncate(text, 6000)
	}
	if result.TimedOut {
		out["note"] = "部分段超时，可用 sections 单独再看"
	}
	return out, nil
}

// linuxHostForAIRead checks the caller may look at the host (no level beyond
// seeing it: like host_diagnose).
func (d *Deps) linuxHostForAIRead(ctx context.Context, call ai.LocalCall, hostID string) error {
	if d.Hosts == nil {
		return errors.New("host inventory is unavailable")
	}
	host, err := d.Hosts.AuthorizeHost(d.user(call), hostID)
	if err != nil {
		return err
	}
	if hostexec.IsWindows(host.OS) {
		return errors.New("只支持 Linux 主机")
	}
	if d.hostAccess(ctx, hostID) == ai.HostAIOff {
		return errWorkspaceAIOff
	}
	return nil
}

var (
	appDomain    = regexp.MustCompile(`^[A-Za-z0-9*]([A-Za-z0-9.*-]{0,251}[A-Za-z0-9])?$`)
	proxiedPort  = regexp.MustCompile(`proxy_pass\s+https?://(?:[^/:;\s]+):(\d{2,5})`)
	upstreamName = regexp.MustCompile(`proxy_pass\s+https?://([A-Za-z0-9_.-]+)[/;\s]`)
)

// appMapNginx prints the nginx server blocks naming D: their file and the
// lines that say where requests go.
const appMapNginx = `command -v nginx >/dev/null 2>&1 || { echo 'NO_NGINX'; exit 0; }
nginx -T 2>/dev/null | awk -v d="$D" '
/^# configuration file /{ f=$4; next }
/^[[:space:]]*upstream[[:space:]]/{ up=1 }
up { l=$0; sub(/^[[:space:]]+/, "", l); if (l ~ /^(upstream|server)[[:space:]]/) print "UP " l; if (l ~ /\}/) up=0; next }
/^[[:space:]]*server[[:space:]]*\{/{ ins=1; depth=0; buf="FILE " f "\n"; hit=0 }
ins { l=$0; sub(/^[[:space:]]+/, "", l); if (l ~ /^(server_name|listen|root|proxy_pass|location|fastcgi_pass|uwsgi_pass|alias|return)[[:space:]]/) buf=buf l "\n"; if (l ~ /^server_name[[:space:]]/ && index(l, d)) hit=1; t=l; n=gsub(/\{/, "", t); t=l; m=gsub(/\}/, "", t); depth+=n-m; if (depth<=0 && m>0) { if (hit) printf "%s--\n", buf; ins=0 } }'`

// appMapPort prints what listens on each port in PORTS and where it lives.
const appMapPort = `for p in $PORTS; do
echo "== PORT $p"
command -v docker >/dev/null 2>&1 && docker ps --filter "publish=$p" --format 'PUBLISHED {{.Names}} {{.Image}}' 2>/dev/null | head -n 3
for pid in $(ss -ltnp "sport = :$p" 2>/dev/null | sed -n 's/.*pid=\([0-9]*\).*/\1/p' | sort -u | head -n 2); do
echo "PID $pid"
echo "USER $(stat -c %U /proc/$pid 2>/dev/null)"
echo "CMD $(tr '\000' ' ' < /proc/$pid/cmdline 2>/dev/null | cut -c1-300)"
cwd=$(readlink /proc/$pid/cwd 2>/dev/null); echo "CWD $cwd"
cg=$(cat /proc/$pid/cgroup 2>/dev/null)
unit=$(printf '%s\n' "$cg" | grep -o '[^/]*\.service' | tail -n 1); echo "UNIT $unit"
[ -n "$unit" ] && systemctl show -p FragmentPath -p WorkingDirectory -p ExecStart "$unit" 2>/dev/null | cut -c1-300 | sed 's/^/SYSTEMD /'
cid=$(printf '%s\n' "$cg" | grep -oE '[0-9a-f]{64}' | head -n 1)
[ -n "$cid" ] && command -v docker >/dev/null 2>&1 && echo "CONTAINER $(docker inspect -f '{{.Name}} {{.Config.Image}} {{range .Mounts}}{{.Source}}:{{.Destination}} {{end}}' "$cid" 2>/dev/null)"
[ -n "$cwd" ] && [ "$cwd" != / ] && command -v git >/dev/null 2>&1 && echo "CODE $(git -c safe.directory='*' -C "$cwd" rev-parse --show-toplevel 2>/dev/null)"
done
done`

func (d *Deps) serverAppMap(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if err := d.linuxHostForAIRead(ctx, call, hostID); err != nil {
		return nil, err
	}
	domain := strings.ToLower(arg(call.Arguments, "domain"))
	port := intArg(call.Arguments, "port", 0, 0, 65535)
	if domain == "" && port == 0 {
		return nil, errors.New("给 domain 或 port 其一")
	}
	if domain != "" && !appDomain.MatchString(domain) {
		return nil, errors.New("domain 不合法")
	}
	out := map[string]any{"hostId": hostID}
	ports := []int{}
	if port > 0 {
		ports = append(ports, port)
	}
	if domain != "" {
		result, err := d.Exec.RunRoot(ctx, d.user(call), hostID, "export LC_ALL=C; D="+shQuote(domain)+"\n"+appMapNginx, 60*time.Second)
		if err != nil {
			return nil, err
		}
		blocks, upstreams := parseNginxBlocks(result.Output)
		out["domain"] = domain
		out["nginx"] = blocks
		if strings.Contains(result.Output, "NO_NGINX") {
			out["nginx"] = "主机上没有 nginx"
		} else if len(blocks) == 0 {
			out["nginx"] = "nginx 里没有 server_name 含这个域名的站点"
		}
		for _, block := range blocks {
			for _, match := range proxiedPort.FindAllStringSubmatch(block, -1) {
				if value, err := strconv.Atoi(match[1]); err == nil {
					ports = append(ports, value)
				}
			}
			for _, match := range upstreamName.FindAllStringSubmatch(block, -1) {
				ports = append(ports, upstreams[match[1]]...)
			}
		}
	}
	ports = uniquePorts(ports)
	if len(ports) > 5 {
		ports = ports[:5]
	}
	if len(ports) > 0 {
		list := make([]string, len(ports))
		for index, value := range ports {
			list[index] = strconv.Itoa(value)
		}
		result, err := d.Exec.RunRoot(ctx, d.user(call), hostID, "export LC_ALL=C; PORTS="+shQuote(strings.Join(list, " "))+"\n"+appMapPort, 60*time.Second)
		if err != nil {
			return nil, err
		}
		out["ports"] = parsePortMap(result.Output)
	}
	out["next"] = "找到代码目录后可用 ws_open 打开它"
	return out, nil
}

// parseNginxBlocks splits the awk output into server blocks and maps
// upstream names to their ports.
func parseNginxBlocks(output string) ([]string, map[string][]int) {
	blocks := []string{}
	upstreams := map[string][]int{}
	current := ""
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "UP upstream "):
			current = strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(line, "UP upstream ")), "{")
			current = strings.TrimSpace(current)
		case strings.HasPrefix(line, "UP server "):
			if index := strings.LastIndex(line, ":"); index > 0 && current != "" {
				digits := strings.TrimRight(line[index+1:], "; ")
				if fields := strings.Fields(digits); len(fields) > 0 {
					if value, err := strconv.Atoi(fields[0]); err == nil {
						upstreams[current] = append(upstreams[current], value)
					}
				}
			}
		case line == "--":
			if len(lines) > 0 {
				blocks = append(blocks, strings.Join(lines, "\n"))
			}
			lines = nil
		case strings.TrimSpace(line) != "" && line != "NO_NGINX":
			lines = append(lines, line)
		}
	}
	if len(blocks) > 10 {
		blocks = blocks[:10]
	}
	return blocks, upstreams
}

func uniquePorts(values []int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, value := range values {
		if value > 0 && value < 65536 && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Ints(out)
	return out
}

func parsePortMap(output string) []map[string]any {
	out := []map[string]any{}
	var current map[string]any
	var process map[string]any
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "== PORT ") {
			value, _ := strconv.Atoi(strings.TrimPrefix(line, "== PORT "))
			current = map[string]any{"port": value, "processes": []map[string]any{}}
			out = append(out, current)
			process = nil
			continue
		}
		if current == nil {
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		value = strings.TrimSpace(value)
		switch key {
		case "PUBLISHED":
			current["docker"] = value
		case "PID":
			process = map[string]any{"pid": value}
			current["processes"] = append(current["processes"].([]map[string]any), process)
		case "USER", "CMD", "CWD", "UNIT", "CONTAINER", "CODE":
			if process != nil && value != "" {
				name := map[string]string{"USER": "user", "CMD": "command", "CWD": "workingDirectory", "UNIT": "systemdUnit", "CONTAINER": "container", "CODE": "gitRepository"}[key]
				if key == "CMD" {
					value = maskSecrets(value)
				}
				process[name] = value
			}
		case "SYSTEMD":
			if process != nil {
				previous, _ := process["systemd"].(string)
				process["systemd"] = strings.TrimSpace(previous + "\n" + maskSecrets(value))
			}
		}
	}
	for _, entry := range out {
		if len(entry["processes"].([]map[string]any)) == 0 && entry["docker"] == nil {
			entry["note"] = "没有进程在这个端口监听"
		}
	}
	return out
}
