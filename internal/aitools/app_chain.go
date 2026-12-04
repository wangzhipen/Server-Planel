package aitools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

// The chain from a workspace to a running site (AG7, design §3.7 and §8):
// service_setup makes a backend a systemd service, site_proxy puts nginx in
// front of it (or of a static folder), ws_deploy ships later versions
// (static sites as release folders behind a "current" link, rolled back on a
// failed check), and project_to_workspace moves a panel project onto a host
// so it can grow there.

var (
	appName      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	envKey       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	unsafeUnit   = regexp.MustCompile(`[\s"'\\%$;]`)
	errAppName   = errors.New("name 只能用小写字母、数字和连字符（最多 40 个），例如 shop-api")
	errNoSystemd = "这台主机没有 systemd"
)

// sudoLine lets a root script run over an SSH login that is not root.
const sudoLine = "S=; [ \"$(id -u)\" = 0 ] || S='sudo -n'\n"

const appDir = "/etc/sp-app"

// managedMark is the first line of every unit the panel writes; a unit
// without it belongs to someone else and is never replaced.
const managedMark = "# Managed by Server Panel AI"

func unitName(name string) string { return "sp-app-" + name + ".service" }

// serviceSpec is a checked service_setup call.
type serviceSpec struct {
	name, user, cwd, command, restart string
	env                               map[string]string
	port                              int
	workspace                         string
}

func serviceSpecFrom(w workspaceCall, arguments map[string]any) (serviceSpec, error) {
	spec := serviceSpec{name: arg(arguments, "name"), command: arg(arguments, "command"), restart: firstNonEmpty(arg(arguments, "restart"), "on-failure"), workspace: w.ws.ID}
	if !appName.MatchString(spec.name) {
		return spec, errAppName
	}
	if spec.command == "" || len(spec.command) > 2000 || strings.ContainsAny(spec.command, "\x00\r\n\t") {
		return spec, errors.New("command 需要是一行命令（最多 2000 字符），例如 node server.js 或 ./bin/api")
	}
	if spec.restart != "on-failure" && spec.restart != "always" {
		return spec, errors.New("restart 只能是 on-failure 或 always")
	}
	spec.port = intArg(arguments, "port", 0, 0, 65535)
	spec.user = firstNonEmpty(arg(arguments, "user"), w.ws.Owner, "root")
	if !ownerName.MatchString(spec.user) {
		return spec, errors.New("user 不是有效的用户名")
	}
	if spec.user == "root" && w.ws.Owner != "" && w.ws.Owner != "root" {
		return spec, fmt.Errorf("项目目录属于 %s，服务不能以 root 运行；省略 user 就以目录属主运行", w.ws.Owner)
	}
	cwd, err := w.targetPath(arg(arguments, "cwd"))
	if err != nil {
		return spec, err
	}
	if unsafeUnit.MatchString(cwd) {
		return spec, errors.New("运行目录的路径里有空格、引号或 % $ ; 这类字符，systemd 服务用不了；换一个目录")
	}
	if strings.HasPrefix(cwd, w.ws.Root+"/"+wsPanelDir) {
		return spec, errPanelArea
	}
	spec.cwd = cwd
	spec.env = map[string]string{}
	if raw, ok := arguments["env"].(map[string]any); ok {
		if len(raw) > 50 {
			return spec, errors.New("env 最多 50 项")
		}
		size := 0
		for key, value := range raw {
			text := fmt.Sprint(value)
			if !envKey.MatchString(key) {
				return spec, fmt.Errorf("环境变量名 %s 不合法", key)
			}
			if strings.ContainsAny(text, "\x00\r\n") {
				return spec, fmt.Errorf("环境变量 %s 的值不能换行", key)
			}
			size += len(key) + len(text)
			spec.env[key] = text
		}
		if size > 16000 {
			return spec, errors.New("env 太大（最多约 16 KB）")
		}
	}
	if spec.port > 0 {
		if _, ok := spec.env["PORT"]; !ok {
			spec.env["PORT"] = strconv.Itoa(spec.port)
		}
	}
	return spec, nil
}

// envFile is the service's environment in systemd's format: every value in
// double quotes with backslashes and quotes escaped.
func (spec serviceSpec) envFile() string {
	keys := make([]string, 0, len(spec.env))
	for key := range spec.env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out strings.Builder
	out.WriteString(managedMark + "\n")
	for _, key := range keys {
		value := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(spec.env[key])
		out.WriteString(key + "=\"" + value + "\"\n")
	}
	return out.String()
}

// launcher starts the command with a login shell (so node from nvm and the
// like are found) in the service's folder.
func (spec serviceSpec) launcher() string {
	return "#!/bin/sh\n" + managedMark + "\ncd " + shQuote(spec.cwd) + " || exit 1\nexec /bin/sh -lc " + shQuote("exec "+spec.command) + "\n"
}

func (spec serviceSpec) unit(root string) string {
	return strings.Join([]string{
		managedMark + " (workspace " + spec.workspace + ")",
		"[Unit]",
		"Description=Server Panel app " + spec.name + " (" + root + ")",
		"After=network-online.target",
		"Wants=network-online.target",
		"",
		"[Service]",
		"Type=simple",
		"User=" + spec.user,
		"WorkingDirectory=" + spec.cwd,
		"EnvironmentFile=" + appDir + "/" + spec.name + ".env",
		"ExecStart=/bin/sh " + appDir + "/" + spec.name + ".sh",
		"Restart=" + spec.restart,
		"RestartSec=3",
		"",
		"[Install]",
		"WantedBy=multi-user.target",
		"",
	}, "\n")
}

// stage uploads files into a private folder in the workspace's panel area
// and returns it; the root script that follows moves them into place.
func (d *Deps) stage(ctx context.Context, w workspaceCall, files map[string]string) (string, error) {
	staging := w.ws.Root + "/" + wsPanelDir + "/tmp/" + randomHex(8)
	prepare := "mkdir -p " + shQuote(staging) + " && chmod 700 " + shQuote(w.ws.Root+"/"+wsPanelDir) + " " + shQuote(staging) + " && echo READY"
	if output, _, err := d.runInWorkspace(ctx, w, prepare, 30*time.Second); err != nil || !strings.Contains(output, "READY") {
		if err == nil {
			err = fmt.Errorf("could not prepare the upload: %s", truncate(output, 200))
		}
		return "", err
	}
	for name, content := range files {
		if err := d.putFile(ctx, w, staging+"/"+name, []byte(content)); err != nil {
			_, _, _ = d.runInWorkspace(context.WithoutCancel(ctx), w, "rm -rf -- "+shQuote(staging), 15*time.Second)
			return "", fmt.Errorf("upload failed: %w", err)
		}
	}
	return staging, nil
}

// waitListening prints LISTEN yes|no after up to 20 seconds of waiting for
// a TCP port on the host.
func waitListening(port int) string {
	p := strconv.Itoa(port)
	return "L=no; i=0; while [ $i -lt 20 ]; do if { ss -ltnH 2>/dev/null || netstat -ltn 2>/dev/null; } | awk '{print $4}' | grep -Eq '[:.]" + p + "$'; then L=yes; break; fi; i=$((i+1)); sleep 1; done; echo \"LISTEN $L\"\n"
}

// httpCheck prints HTTP <code> for a request from the host itself.
func httpCheck(port int, host, target string) string {
	if target == "" || !strings.HasPrefix(target, "/") {
		target = "/" + strings.TrimPrefix(target, "/")
	}
	header := ""
	if host != "" {
		header = " -H " + shQuote("Host: "+host)
	}
	return "echo \"HTTP $(curl -s -o /dev/null -m 10 -w '%{http_code}'" + header + " " + shQuote(fmt.Sprintf("http://127.0.0.1:%d%s", port, target)) + " 2>/dev/null)\"\n"
}

// lineValue finds "KEY value" in a script's output.
func lineValue(output, key string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, key+" ") {
			return strings.TrimSpace(strings.TrimPrefix(line, key+" "))
		}
		if line == key {
			return ""
		}
	}
	return ""
}

// afterMarker is the output after a "__LOG" line.
func afterMarker(output, marker string) string {
	if _, rest, ok := strings.Cut(output, marker+"\n"); ok {
		return strings.TrimSpace(rest)
	}
	return ""
}

func healthyCode(code string) bool {
	return strings.HasPrefix(code, "2") || strings.HasPrefix(code, "3")
}

func (d *Deps) serviceSetup(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.hostChangeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	spec, err := serviceSpecFrom(w, call.Arguments)
	if err != nil {
		return nil, err
	}
	staging, err := d.stage(ctx, w, map[string]string{"unit": spec.unit(w.ws.Root), "env": spec.envFile(), "run.sh": spec.launcher()})
	if err != nil {
		return nil, err
	}
	unit := unitName(spec.name)
	script := sudoLine + "T=" + shQuote(staging) + "; U=/etc/systemd/system/" + unit + "; D=" + appDir + "\n" +
		"fail() { rm -rf -- \"$T\"; echo \"ERR $1\"; exit 6; }\n" +
		"command -v systemctl >/dev/null 2>&1 || fail " + shQuote(errNoSystemd) + "\n" +
		"id -u " + shQuote(spec.user) + " >/dev/null 2>&1 || fail " + shQuote("主机上没有用户 "+spec.user) + "\n" +
		"inside " + shQuote(spec.cwd) + "\n[ -d \"$P\" ] || fail '运行目录不存在'\n" +
		"if [ -e \"$U\" ] && ! $S grep -q " + shQuote("^"+managedMark) + " \"$U\"; then fail '已有同名的 systemd 服务，不是面板建的；换一个 name'; fi\n" +
		"$S mkdir -p \"$D\" && $S chmod 755 \"$D\" || fail '不能创建 " + appDir + "（需要 root 或免密 sudo）'\n" +
		"$S install -m 600 -o root -g root \"$T/env\" \"$D/" + spec.name + ".env\" && $S install -m 755 -o root -g root \"$T/run.sh\" \"$D/" + spec.name + ".sh\" && $S install -m 644 -o root -g root \"$T/unit\" \"$U\" || fail '写入服务文件失败'\n" +
		"rm -rf -- \"$T\"\n" +
		"$S systemctl daemon-reload; $S systemctl enable " + unit + " >/dev/null 2>&1; $S systemctl restart " + unit + "\n" +
		"sleep 5\necho \"ACTIVE $($S systemctl is-active " + unit + " 2>/dev/null)\"\n"
	if spec.port > 0 {
		script += waitListening(spec.port)
	}
	script += "echo __LOG\n$S journalctl -u " + unit + " -n 30 --no-pager 2>/dev/null | tail -n 30\n"
	output, _, err := d.runInWorkspace(ctx, w, script, 120*time.Second)
	if err != nil {
		return nil, err
	}
	active := lineValue(output, "ACTIVE")
	result := map[string]any{"workspaceId": w.ws.ID, "hostId": w.ws.HostID, "name": spec.name, "unit": unit, "user": spec.user, "cwd": relPath(w.ws.Root, spec.cwd), "status": active, "envFile": appDir + "/" + spec.name + ".env", "envKeys": len(spec.env)}
	verified := active == "active"
	if spec.port > 0 {
		listening := lineValue(output, "LISTEN") == "yes"
		result["port"] = spec.port
		result["listening"] = listening
		verified = verified && listening
		if active == "active" && !listening {
			result["note"] = fmt.Sprintf("服务在运行，但 20 秒内没有监听 %d 端口：确认程序读取 PORT 环境变量，或看日志", spec.port)
		}
	}
	result["verified"] = verified
	if !verified {
		result["logs"] = truncate(maskSecrets(afterMarker(output, "__LOG")), 4000)
		if result["note"] == nil {
			result["note"] = "服务没有正常运行，见 logs；改好后再调用 service_setup（同一个 name 会覆盖并重启）"
		}
	} else {
		result["next"] = "用 site_proxy 让 nginx 反代到这个端口；以后发布新版本用 ws_deploy mode=service"
	}
	d.auditChain(ctx, call, w.ws.HostID, "ai.service_setup", unit, verified, spec.command)
	return result, nil
}

func (d *Deps) serviceRemove(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.hostChangeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	name := arg(call.Arguments, "name")
	if !appName.MatchString(name) {
		return nil, errAppName
	}
	unit := unitName(name)
	script := sudoLine + "U=/etc/systemd/system/" + unit + "\n" +
		"[ -e \"$U\" ] || { echo 'ERR 没有这个服务（" + unit + "）'; exit 6; }\n" +
		"$S grep -q " + shQuote("^"+managedMark) + " \"$U\" || { echo 'ERR 这个服务不是面板建的，不会删除'; exit 6; }\n" +
		"$S systemctl disable --now " + unit + " >/dev/null 2>&1; $S rm -f -- \"$U\" " + appDir + "/" + name + ".env " + appDir + "/" + name + ".sh; $S systemctl daemon-reload; $S systemctl reset-failed " + unit + " >/dev/null 2>&1\n" +
		"[ -e \"$U\" ] && echo 'REMOVED no' || echo 'REMOVED yes'\n"
	output, _, err := d.runInWorkspace(ctx, w, script, 60*time.Second)
	if err != nil {
		return nil, err
	}
	removed := lineValue(output, "REMOVED") == "yes"
	d.auditChain(ctx, call, w.ws.HostID, "ai.service_remove", unit, removed, "")
	return map[string]any{"workspaceId": w.ws.ID, "hostId": w.ws.HostID, "unit": unit, "verified": removed}, nil
}

// sitePlan is a checked site_proxy call.
type sitePlan struct {
	request      protocol.OperationRequest
	exists       bool
	installNginx bool
	staticDir    bool
}

// websiteState reads whether the host has the site and a usable nginx.
func (d *Deps) websiteState(ctx context.Context, user hosts.User, hostID, domain string) (exists, install bool, err error) {
	listing, err := d.Operations.Run(ctx, user, hostID, protocol.OperationRequest{Area: "website", Action: "list"})
	if err != nil {
		return false, false, fmt.Errorf("could not read the host's websites: %w", err)
	}
	return readWebsiteListing(listing.Output, domain)
}

// readWebsiteListing reads the website list: whether the site is there and
// whether nginx has to be installed first. It refuses a host whose web ports
// belong to another server: a foreign nginx, or Apache when nginx is missing.
func readWebsiteListing(output, domain string) (exists, install bool, err error) {
	apache := ""
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		switch {
		case len(fields) > 1 && fields[0] == "site" && fields[1] == domain:
			exists = true
		case len(fields) > 1 && fields[0] == "nginx" && fields[1] == "foreign":
			return false, false, errors.New("this host runs an nginx the panel does not manage (BaoTa or a source build), so the panel can't add a site to it")
		case len(fields) > 1 && fields[0] == "nginx" && fields[1] == "missing":
			install = true
		case len(fields) > 1 && fields[0] == "apache":
			apache = fields[1]
		}
	}
	if install && apache != "" {
		return false, false, apacheHoldsWeb(apache)
	}
	return exists, install, nil
}

// apacheHoldsWeb is the answer for a host whose sites Apache serves: the
// panel's sites run on nginx, and installing nginx beside a running Apache
// would fight it for ports 80/443 and could take the existing sites down.
func apacheHoldsWeb(unit string) error {
	return fmt.Errorf("this host serves its websites with Apache (%s), which holds ports 80/443; the panel's website module runs on nginx and will not install a second web server beside it. The Apache sites are still there; manage them in Apache, or move them to nginx first", unit)
}

// upstreamURL accepts a port or a local http address.
func upstreamURL(raw string) (string, error) {
	if port, err := strconv.Atoi(raw); err == nil {
		if port < 1 || port > 65535 {
			return "", errors.New("upstream 端口不合法")
		}
		return fmt.Sprintf("http://127.0.0.1:%d", port), nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("upstream 需要是端口号（如 3000）或地址（如 http://127.0.0.1:3000）")
	}
	return strings.TrimRight(raw, "/"), nil
}

func (d *Deps) planSite(ctx context.Context, call ai.LocalCall) (workspaceCall, sitePlan, error) {
	var plan sitePlan
	w, err := d.hostChangeWorkspace(ctx, call)
	if err != nil {
		return w, plan, err
	}
	if d.Operations == nil {
		return w, plan, ai.ErrUnavailable
	}
	upstream, static := arg(call.Arguments, "upstream"), arg(call.Arguments, "staticDir")
	if (upstream == "") == (static == "") {
		return w, plan, errors.New("upstream（后端端口或地址）和 staticDir（静态目录）二选一")
	}
	request := protocol.OperationRequest{Area: "website", Action: "create", Domain: arg(call.Arguments, "domain"), Port: intArg(call.Arguments, "port", 0, 0, 65535), Confirm: true}
	if upstream != "" {
		if request.Proxy, err = upstreamURL(upstream); err != nil {
			return w, plan, err
		}
	} else {
		plan.staticDir = true
		if path.IsAbs(static) && !strings.HasPrefix(static, w.ws.Root+"/") && static != w.ws.Root {
			// A release folder from ws_deploy (/var/www/<name>/current).
			if !safeProjectRoot(path.Clean(static)) {
				return w, plan, errors.New("staticDir 需要在工作区里，或在 /var/www/、/srv/ 下（ws_deploy 发布的目录）")
			}
			request.Root = path.Clean(static)
		} else {
			if request.Root, err = w.targetPath(static); err != nil {
				return w, plan, err
			}
			if strings.HasPrefix(request.Root, w.ws.Root+"/"+wsPanelDir) {
				return w, plan, errPanelArea
			}
		}
	}
	if err := operations.ValidateRequest(request); err != nil && err != operations.ErrConfirmation {
		return w, plan, fmt.Errorf("domain、port、upstream 或 staticDir 不合法：%w", err)
	}
	plan.request = request
	plan.exists, plan.installNginx, err = d.websiteState(ctx, d.user(call), w.ws.HostID, request.Domain)
	return w, plan, err
}

func siteAddress(domain string, port int) string {
	if port > 0 && port != 80 {
		return fmt.Sprintf("http://%s:%d/", domain, port)
	}
	return "http://" + domain + "/"
}

func (d *Deps) prepareSite(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	_, plan, err := d.planSite(ctx, call)
	if err != nil {
		return "", nil, err
	}
	lines := []string{"建立 nginx 站点 " + siteAddress(plan.request.Domain, plan.request.Port)}
	if plan.request.Proxy != "" {
		lines = append(lines, "反向代理到："+plan.request.Proxy+"（支持 WebSocket）")
	} else {
		lines = append(lines, "静态目录："+plan.request.Root)
	}
	if plan.installNginx {
		lines = append(lines, "这台主机还没有 nginx，会先安装")
	}
	if plan.exists {
		lines = append(lines, "这个网站已存在：它的配置会被替换")
	}
	if reason := arg(call.Arguments, "reason"); reason != "" {
		lines = append(lines, "原因："+truncate(reason, 200))
	}
	return strings.Join(lines, "\n"), call.Arguments, nil
}

func (d *Deps) siteProxy(ctx context.Context, call ai.LocalCall) (any, error) {
	w, plan, err := d.planSite(ctx, call)
	if err != nil {
		return nil, err
	}
	user := d.user(call)
	if plan.installNginx {
		if _, err := d.Operations.Run(ctx, user, w.ws.HostID, protocol.OperationRequest{Area: "website", Action: "install", Confirm: true}); err != nil {
			return nil, fmt.Errorf("installing nginx failed: %w", err)
		}
	}
	if _, err := d.Operations.Run(ctx, user, w.ws.HostID, plan.request); err != nil {
		return nil, fmt.Errorf("creating the site failed: %w", err)
	}
	port := plan.request.Port
	if port == 0 {
		port = 80
	}
	output, _, err := d.runInWorkspace(ctx, w, httpCheck(port, plan.request.Domain, "/"), 30*time.Second)
	code := lineValue(output, "HTTP")
	result := map[string]any{"workspaceId": w.ws.ID, "hostId": w.ws.HostID, "domain": plan.request.Domain, "port": port, "url": siteAddress(plan.request.Domain, plan.request.Port), "httpStatus": code, "replaced": plan.exists}
	if plan.request.Proxy != "" {
		result["upstream"] = plan.request.Proxy
	} else {
		result["root"] = plan.request.Root
	}
	switch {
	case err != nil || code == "" || code == "000":
		result["verified"] = false
		result["note"] = "站点已建好，但没能从主机上访问它"
	case plan.request.Proxy != "" && (code == "502" || code == "504"):
		result["verified"] = false
		result["note"] = "站点已建好，后端没有应答：先用 service_setup 启动后端，或检查 upstream 端口"
	case code == "403" && plan.staticDir:
		result["verified"] = false
		result["note"] = "nginx 读不到这个目录（例如在 /root 或私有的家目录下）：用 ws_deploy 把构建产物发布到 /var/www/<name>，再把 staticDir 指向 /var/www/<name>/current"
	default:
		result["verified"] = plan.request.Proxy != "" || healthyCode(code)
	}
	result["reachability"] = "从主机自身检查；外网打不开时检查主机防火墙、云安全组和域名解析"
	d.auditChain(ctx, call, w.ws.HostID, "ai.site_proxy", plan.request.Domain, result["verified"] == true, firstNonEmpty(plan.request.Proxy, plan.request.Root))
	return result, nil
}

// deployTarget is where a static site's releases live.
func deployTarget(arguments map[string]any) (string, error) {
	name := arg(arguments, "name")
	target := arg(arguments, "target")
	if target == "" {
		if !appName.MatchString(name) {
			return "", errors.New("静态发布需要 name（如 shop，发布到 /var/www/shop）或 target")
		}
		target = "/var/www/" + name
	}
	if !safeProjectRoot(target) || unsafeUnit.MatchString(target) {
		return "", errors.New("target 需要是 /var/www/、/srv/ 或 /opt/server-panel/www/ 下的目录，路径里不能有空格和引号")
	}
	return target, nil
}

// deployMode is the mode asked for, or the one the workspace suggests.
func deployMode(ws ai.Workspace, arguments map[string]any) string {
	if mode := arg(arguments, "mode"); mode != "" {
		return mode
	}
	for _, marker := range anyStringList(ws.Detected["markers"]) {
		if marker == "docker-compose.yml" || marker == "compose.yaml" || marker == "docker-compose.yaml" || marker == "compose.yml" {
			return "compose"
		}
	}
	if arg(arguments, "target") != "" {
		return "static"
	}
	return ""
}

// prepareWsDeploy refuses a deployment that cannot run before the card shows.
func (d *Deps) prepareWsDeploy(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	w, err := d.hostWorkspace(ctx, call)
	if err != nil {
		return "", nil, err
	}
	switch deployMode(w.ws, call.Arguments) {
	case "static":
		_, err = deployTarget(call.Arguments)
		return "", nil, err
	case "service", "compose":
		return "", nil, nil
	}
	return "", nil, errors.New("mode 需要是 static（构建产物按版本发布到 /var/www/<name>）、service（构建后重启 service_setup 建的服务）或 compose（docker compose up -d --build）")
}

func (d *Deps) askForDeploy(ctx context.Context, call ai.LocalCall) bool {
	w, err := d.hostWorkspace(ctx, call)
	if err != nil {
		return false
	}
	key := deployKey(w.ws, call.Arguments)
	for _, trusted := range w.ws.Trusted {
		if trusted == key {
			return false
		}
	}
	return true
}

// deployKey names a deployment the user approved once: the same mode and
// target deploy again without a card.
func deployKey(ws ai.Workspace, arguments map[string]any) string {
	target, _ := deployTarget(arguments)
	return "deploy:" + deployMode(ws, arguments) + ":" + arg(arguments, "name") + ":" + target
}

func (d *Deps) wsDeploy(ctx context.Context, call ai.LocalCall) (any, error) {
	w, err := d.hostChangeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	mode := deployMode(w.ws, call.Arguments)
	var result map[string]any
	switch mode {
	case "static":
		result, err = d.deployStatic(ctx, w)
	case "service":
		result, err = d.deployService(ctx, w)
	case "compose":
		result, err = d.deployCompose(ctx, w)
	default:
		return nil, errors.New("mode 需要是 static（构建产物按版本发布到 /var/www/<name>）、service（构建后重启 service_setup 建的服务）或 compose（docker compose up -d --build）")
	}
	if err != nil {
		return nil, err
	}
	result["mode"] = mode
	result["workspaceId"] = w.ws.ID
	result["hostId"] = w.ws.HostID
	_ = d.AI.TrustWorkspaceCommand(ctx, call.UserID, w.ws.ID, deployKey(w.ws, call.Arguments))
	verified, _ := result["verified"].(bool)
	d.auditChain(ctx, call, w.ws.HostID, "ai.ws_deploy", mode+" "+firstNonEmpty(arg(call.Arguments, "name"), arg(call.Arguments, "target")), verified, field(result, "release"))
	return result, nil
}

// build runs the project's build unless the call skips it; a failed build
// stops the deployment with nothing changed.
func (d *Deps) deployBuild(ctx context.Context, w workspaceCall) (map[string]any, bool, error) {
	if skip, _ := w.call.Arguments["skipBuild"].(bool); skip {
		return nil, true, nil
	}
	command, err := standardCommand(w.ws, "build", "")
	if err != nil {
		return nil, true, nil // nothing to build
	}
	run, err := d.runWorkspaceCommand(ctx, w, w.ws.Root, command, maxSyncCommandSeconds)
	if err != nil {
		return nil, false, err
	}
	build := run.toMap(command)
	if run.exitCode != 0 {
		return map[string]any{"verified": false, "build": build, "note": "构建失败，什么都没有发布；修好后再部署"}, false, nil
	}
	return map[string]any{"build": map[string]any{"command": command, "seconds": build["seconds"]}}, true, nil
}

func (d *Deps) deployStatic(ctx context.Context, w workspaceCall) (map[string]any, error) {
	arguments := w.call.Arguments
	target, err := deployTarget(arguments)
	if err != nil {
		return nil, err
	}
	keep := intArg(arguments, "keep", 5, 2, 20)
	check := d.healthScript(arguments)
	if rollback, _ := arguments["rollback"].(bool); rollback {
		script := sudoLine + "T=" + shQuote(target) + "\n" +
			"[ -L \"$T/current\" ] || { echo 'ERR 这个目录还没有按版本发布过'; exit 6; }\n" +
			"cur=$(basename \"$(readlink \"$T/current\")\"); prev=$(ls -1 \"$T/releases\" | sort | awk -v c=\"$cur\" '$0 < c' | tail -n 1)\n" +
			"[ -n \"$prev\" ] || { echo 'ERR 没有更早的版本可以回滚'; exit 6; }\n" +
			"$S ln -sfn \"releases/$prev\" \"$T/current.next\" && $S mv -Tf \"$T/current.next\" \"$T/current\" && echo \"RELEASE $prev\" && echo \"PREVIOUS $cur\"\n" + check
		output, _, err := d.runInWorkspace(ctx, w, script, 60*time.Second)
		if err != nil {
			return nil, err
		}
		result := map[string]any{"target": target, "current": target + "/current", "release": lineValue(output, "RELEASE"), "replaced": lineValue(output, "PREVIOUS"), "rolledBack": true}
		healthResult(result, output, check != "")
		return result, nil
	}
	result, ok, err := d.deployBuild(ctx, w)
	if err != nil || !ok {
		return result, err
	}
	if result == nil {
		result = map[string]any{}
	}
	source := arg(arguments, "source")
	if source == "" {
		output, _, err := d.runInWorkspace(ctx, w, "for d in dist build out public .; do if [ -f \"$R/$d/index.html\" ]; then echo \"FOUND $d\"; break; fi; done", 20*time.Second)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(lastLine(output), "FOUND ") {
			return nil, errors.New("没有找到 index.html（找过 dist、build、out、public 和根目录）；用 source 指定构建产物目录")
		}
		source = strings.TrimPrefix(lastLine(output), "FOUND ")
	}
	src, err := w.targetPath(source)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(src, w.ws.Root+"/"+wsPanelDir) {
		return nil, errPanelArea
	}
	script := sudoLine + "T=" + shQuote(target) + "\ninside " + shQuote(src) + "\n" +
		"[ -d \"$P\" ] || { echo 'ERR 构建产物目录不存在'; exit 6; }\n" +
		"if [ -e \"$T/current\" ] && [ ! -L \"$T/current\" ]; then echo 'ERR 目标目录里的 current 不是版本链接；换一个 target'; exit 6; fi\n" +
		"if [ -d \"$T\" ] && [ ! -d \"$T/releases\" ] && [ -n \"$(ls -A \"$T\" 2>/dev/null)\" ]; then echo 'ERR 目标目录已有内容，不是按版本发布的；换一个 target'; exit 6; fi\n" +
		"ts=$(date -u +%Y%m%d-%H%M%S); N=\"$T/releases/$ts\"\n" +
		"$S mkdir -p \"$N\" && $S cp -a \"$P/.\" \"$N/\" && $S chown -R root:root \"$N\" && $S chmod -R u=rwX,go=rX \"$N\" && $S chmod 755 \"$T\" \"$T/releases\" || { $S rm -rf -- \"$N\"; echo 'ERR 复制构建产物失败'; exit 6; }\n" +
		"prev=; [ -L \"$T/current\" ] && prev=$(basename \"$(readlink \"$T/current\")\")\n" +
		"$S ln -sfn \"releases/$ts\" \"$T/current.next\" && $S mv -Tf \"$T/current.next\" \"$T/current\" || { echo 'ERR 切换版本失败'; exit 6; }\n" +
		"echo \"RELEASE $ts\"; echo \"PREVIOUS $prev\"; echo \"FILES $(find \"$N\" -type f | wc -l)\"\n" +
		"ls -1 \"$T/releases\" | sort -r | awk 'NR>" + strconv.Itoa(keep) + "' | while read -r old; do [ \"$old\" = \"$prev\" ] || $S rm -rf -- \"$T/releases/$old\"; done\n" +
		check
	output, _, err := d.runInWorkspace(ctx, w, script, 180*time.Second)
	if err != nil {
		return nil, err
	}
	release, previous := lineValue(output, "RELEASE"), lineValue(output, "PREVIOUS")
	result["target"] = target
	result["current"] = target + "/current"
	result["release"] = release
	result["replaced"] = previous
	result["files"], _ = strconv.Atoi(lineValue(output, "FILES"))
	result["source"] = relPath(w.ws.Root, src)
	healthResult(result, output, check != "")
	if result["verified"] == false && previous != "" {
		// The check failed: the previous release goes back up.
		back := sudoLine + "T=" + shQuote(target) + "\n$S ln -sfn " + shQuote("releases/"+previous) + " \"$T/current.next\" && $S mv -Tf \"$T/current.next\" \"$T/current\" && echo BACK\n"
		if output, _, err := d.runInWorkspace(ctx, w, back, 30*time.Second); err == nil && strings.Contains(output, "BACK") {
			result["rolledBack"] = true
			result["current_release"] = previous
			result["note"] = "新版本没通过检查，已自动回滚到 " + previous + "；新版本保留在 releases/" + release
		}
	}
	if result["verified"] == true || check == "" {
		result["next"] = "网站根目录指向 " + target + "/current（还没有站点就用 site_proxy staticDir=" + target + "/current 建站）；出问题用 ws_deploy rollback=true 回到上一个版本"
	}
	return result, nil
}

// healthScript checks the deployed site from the host when the call says
// where it answers (port, domain or healthUrl); empty when it does not.
func (d *Deps) healthScript(arguments map[string]any) string {
	port := intArg(arguments, "port", 0, 0, 65535)
	domain := arg(arguments, "domain")
	target := arg(arguments, "healthUrl")
	if port == 0 && domain == "" && target == "" {
		return ""
	}
	if port == 0 {
		port = 80
	}
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		return "echo \"HTTP $(curl -s -o /dev/null -m 10 -w '%{http_code}' " + shQuote(target) + " 2>/dev/null)\"\n"
	}
	return "sleep 1\n" + httpCheck(port, domain, firstNonEmpty(target, "/"))
}

// healthResult reads the check's answer into result.
func healthResult(result map[string]any, output string, checked bool) {
	if !checked {
		result["verified"] = true
		result["note"] = "已发布；没有给 port / domain / healthUrl，没有做访问检查"
		return
	}
	code := lineValue(output, "HTTP")
	result["httpStatus"] = code
	result["verified"] = healthyCode(code)
	if !healthyCode(code) {
		result["note"] = "访问检查没通过（HTTP " + firstNonEmpty(code, "无应答") + "）"
	}
}

func (d *Deps) deployService(ctx context.Context, w workspaceCall) (map[string]any, error) {
	name := arg(w.call.Arguments, "name")
	if !appName.MatchString(name) {
		return nil, errors.New("mode=service 需要 name（service_setup 建服务时用的名字）")
	}
	unit := unitName(name)
	result, ok, err := d.deployBuild(ctx, w)
	if err != nil || !ok {
		return result, err
	}
	if result == nil {
		result = map[string]any{}
	}
	script := sudoLine + "U=/etc/systemd/system/" + unit + "\n" +
		"[ -e \"$U\" ] || { echo 'ERR 没有 " + unit + "：先用 service_setup 建服务'; exit 6; }\n" +
		"$S systemctl restart " + unit + "; sleep 3; echo \"ACTIVE $($S systemctl is-active " + unit + " 2>/dev/null)\"\n"
	if port := intArg(w.call.Arguments, "port", 0, 0, 65535); port > 0 {
		script += waitListening(port)
	}
	check := d.healthScript(w.call.Arguments)
	script += check + "echo __LOG\n$S journalctl -u " + unit + " -n 30 --no-pager 2>/dev/null | tail -n 30\n"
	output, _, err := d.runInWorkspace(ctx, w, script, 90*time.Second)
	if err != nil {
		return nil, err
	}
	active := lineValue(output, "ACTIVE")
	result["unit"] = unit
	result["status"] = active
	verified := active == "active"
	if check != "" {
		code := lineValue(output, "HTTP")
		result["httpStatus"] = code
		verified = verified && healthyCode(code)
	}
	result["verified"] = verified
	if !verified {
		result["logs"] = truncate(maskSecrets(afterMarker(output, "__LOG")), 4000)
		result["note"] = "重启后检查没通过，见 logs；代码可用 ws_revert 退回本次运行之前，再部署一次"
	}
	return result, nil
}

func (d *Deps) deployCompose(ctx context.Context, w workspaceCall) (map[string]any, error) {
	check := d.healthScript(w.call.Arguments)
	script := sudoLine + "cd -- \"$R\" || exit 3\n" +
		"if $S docker compose version >/dev/null 2>&1; then DC=\"$S docker compose\"; elif command -v docker-compose >/dev/null 2>&1; then DC=\"$S docker-compose\"; else echo 'ERR 这台主机没有 docker compose'; exit 6; fi\n" +
		"O=$(mktemp); $DC up -d --build > \"$O\" 2>&1; c=$?; echo \"EXIT $c\"; echo __OUT; tail -c 6000 \"$O\"; rm -f \"$O\"; echo __PS\n$DC ps 2>&1 | tail -n 20\necho __END\n" + check
	output, _, err := d.runInWorkspace(ctx, w, script, 600*time.Second)
	if err != nil {
		return nil, err
	}
	exit := lineValue(output, "EXIT")
	out, _, _ := strings.Cut(afterMarker(output, "__OUT"), "\n__PS")
	ps, _, _ := strings.Cut(afterMarker(output, "__PS"), "\n__END")
	result := map[string]any{"exitCode": exit, "services": strings.TrimSpace(ps)}
	verified := exit == "0"
	if check != "" {
		code := lineValue(output, "HTTP")
		result["httpStatus"] = code
		verified = verified && healthyCode(code)
	}
	result["verified"] = verified
	if !verified {
		result["output"] = truncate(maskSecrets(out), 6000)
		if block := firstError(out); block != "" {
			result["firstError"] = block
		}
	}
	return result, nil
}

// projectToWorkspace puts a panel project on a host and opens it as a
// workspace, so it can be edited, built and deployed there.
func (d *Deps) projectToWorkspace(ctx context.Context, call ai.LocalCall) (any, error) {
	if arg(call.Arguments, "workspaceId") != "" {
		return d.projectIntoWorkspace(ctx, call)
	}
	if arg(call.Arguments, "root") == "" {
		return nil, errors.New("需要 root（主机上的空目录）或 workspaceId（已打开的工作区，本机文件夹也可以）")
	}
	if d.AI == nil || d.Exec == nil {
		return nil, ai.ErrUnavailable
	}
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	root, err := cleanWorkspaceRoot(arg(call.Arguments, "root"))
	if err != nil {
		return nil, err
	}
	if err := d.linuxHostForAI(ctx, call, hostID); err != nil {
		return nil, err
	}
	if err := d.requireLevel(call, hostID, hosts.LevelManage); err != nil {
		return nil, err
	}
	if d.hostAccess(ctx, hostID) == ai.HostAIReadOnly {
		return nil, ai.ErrHostAIReadOnly
	}
	owner := arg(call.Arguments, "owner")
	if owner != "" && !ownerName.MatchString(owner) {
		return nil, errors.New("owner 不是有效的用户名")
	}
	project, err := d.AI.Project(ctx, call.UserID, arg(call.Arguments, "project"), true)
	if err != nil {
		return nil, err
	}
	if len(project.Files) == 0 {
		return nil, errors.New("this project has no files yet")
	}
	user := d.user(call)
	check := sudoLine + "D=" + shQuote(root) + "\nif [ -e \"$D\" ] && [ -n \"$($S ls -A \"$D\" 2>/dev/null)\" ]; then echo 'NOTEMPTY'; else echo 'EMPTY'; fi\n"
	if owner != "" {
		check += "id -u " + shQuote(owner) + " >/dev/null 2>&1 || echo NOUSER\n"
	}
	out, err := d.Exec.Run(ctx, user, hostID, check, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if strings.Contains(out.Output, "NOTEMPTY") {
		return nil, fmt.Errorf("目录 %s 已有文件；换一个空目录", root)
	}
	if strings.Contains(out.Output, "NOUSER") {
		return nil, fmt.Errorf("主机上没有用户 %s", owner)
	}
	if err := d.uploadProject(ctx, user, deployPlan{hostID: hostID, root: root, project: project}); err != nil {
		return nil, err
	}
	if owner != "" {
		if out, err := d.Exec.RunRoot(ctx, user, hostID, sudoLine+"$S chown -R "+shQuote(owner)+": "+shQuote(root), 60*time.Second); err != nil || out.ExitCode != 0 {
			return nil, fmt.Errorf("files were copied but changing their owner failed: %s", deployFailure(out, err))
		}
	}
	opened, err := d.wsOpen(ctx, ai.LocalCall{UserID: call.UserID, Role: call.Role, HostID: hostID, Arguments: map[string]any{"hostId": hostID, "root": root}})
	if err != nil {
		return nil, fmt.Errorf("files were copied to %s but opening the workspace failed: %w", root, err)
	}
	result := asMap(opened)
	result["files"] = len(project.Files)
	result["project"] = project.Name
	result["root"] = root
	result["verified"] = true
	d.auditChain(ctx, call, hostID, "ai.project_to_workspace", root, true, project.Name)
	return result, nil
}

func (d *Deps) auditChain(ctx context.Context, call ai.LocalCall, hostID, action, target string, ok bool, detail string) {
	if d.Audit == nil {
		return
	}
	outcome := "success"
	if !ok {
		outcome = "failure"
	}
	audit.RecordBestEffort(ctx, d.Audit, audit.Event{UserID: call.UserID, Role: call.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome, Message: truncate(maskSecrets(detail), 300)})
}

func (d *Deps) chainTools() []ai.LocalTool {
	tools := []ai.LocalTool{
		{Name: "service_setup", Risk: "L2", Description: "把工作区里的后端做成 systemd 服务（sp-app-<name>），开机自启、崩溃重启，以目录属主身份运行；环境变量写入只有 root 能读的文件，不进代码目录。等 5 秒确认在运行，给了 port 时还确认端口在监听（并自动设置 PORT 环境变量）。同一个 name 再调用会覆盖配置并重启。", Parameters: wsParams(map[string]any{
			"name":    str("服务名：小写字母、数字、连字符，如 shop-api"),
			"command": str("启动命令（前台运行，不要加 &），如 node server.js、./bin/api、.venv/bin/uvicorn main:app --host 127.0.0.1 --port 8000"),
			"cwd":     str("相对工作区根的运行目录，默认根目录"),
			"env":     map[string]any{"type": "object", "description": "环境变量，如 {\"DATABASE_URL\": \"…\"}", "additionalProperties": map[string]any{"type": "string"}},
			"port":    integer("服务监听的端口（建议只监听 127.0.0.1），用于检查"),
			"user":    str("运行用户，默认目录属主"),
			"restart": str("on-failure（默认）或 always"),
			"reason":  str("原因，展示给用户"),
		}, "name", "command"), Summary: func(arguments map[string]any) string {
			text := "建立 systemd 服务 " + unitName(arg(arguments, "name")) + "\n启动命令：" + arg(arguments, "command")
			if port := intArg(arguments, "port", 0, 0, 65535); port > 0 {
				text += "\n端口：" + strconv.Itoa(port)
			}
			return text + "\n开机自启，崩溃后自动重启"
		}, Run: d.serviceSetup},
		{Name: "service_remove", Risk: "L2", Description: "停止并删除 service_setup 建的服务（只删面板建的 sp-app-* 服务）。", Parameters: wsParams(map[string]any{"name": str("服务名"), "reason": str("原因")}, "name"), Summary: func(arguments map[string]any) string {
			return "停止并删除服务 " + unitName(arg(arguments, "name"))
		}, Run: d.serviceRemove},
		{Name: "ws_deploy", Risk: "L2", ConfirmWhen: d.askForDeploy, Description: "发布工作区的新版本，先构建（失败就什么都不改）：mode=static 把构建产物复制成 <target>/releases/<时间>，再把 <target>/current 切过去，保留最近几个版本，检查不通过自动回滚；rollback=true 回到上一个版本。mode=service 构建后重启 service_setup 建的服务并检查。mode=compose 运行 docker compose up -d --build。给 port / domain / healthUrl 时从主机内访问检查。同一个发布目标确认过一次后不再询问。", Parameters: wsParams(map[string]any{
			"mode":      str("static、service 或 compose（有 compose 文件时默认 compose）"),
			"name":      str("static：发布名（默认发布到 /var/www/<name>）；service：服务名"),
			"target":    str("static：发布目录，默认 /var/www/<name>；只能在 /var/www/、/srv/ 或 /opt/server-panel/www/ 下"),
			"source":    str("static：构建产物目录，默认自动找 dist、build、out、public"),
			"skipBuild": map[string]any{"type": "boolean", "description": "不构建，直接发布"},
			"rollback":  map[string]any{"type": "boolean", "description": "static：回到上一个版本"},
			"keep":      integer("static：保留几个版本，默认 5"),
			"port":      integer("检查用：网站或服务的端口"),
			"domain":    str("检查用：网站域名（作为 Host 头）"),
			"healthUrl": str("检查用：路径如 /api/health，或完整地址"),
			"reason":    str("原因，展示给用户"),
		}), Summary: func(arguments map[string]any) string {
			if rollback, _ := arguments["rollback"].(bool); rollback {
				return "回滚到上一个版本：" + firstNonEmpty(arg(arguments, "target"), "/var/www/"+arg(arguments, "name"))
			}
			mode := firstNonEmpty(arg(arguments, "mode"), "自动")
			return "发布新版本（" + mode + "）：" + firstNonEmpty(arg(arguments, "target"), arg(arguments, "name")) + "\n先构建，检查不通过时静态站自动回滚\n确认后，同一个发布目标不再询问。"
		}, Prepare: d.prepareWsDeploy, Run: d.wsDeploy},
	}
	tools = append(tools, ai.LocalTool{Name: "ws_create", Risk: "L2", Description: "在主机上新建一个空的项目目录并打开成工作区（可指定属主、可 git init），用于从零开始的新项目；确认后这个工作区里的文件改动不再逐个询问。目录已存在时用 ws_open。", Parameters: object(map[string]any{
		"hostId": str(hostIDHelp),
		"root":   str("新目录的绝对路径，如 /srv/apps/shop"),
		"owner":  str("目录属主（可选，如 deploy）；默认 root"),
		"git":    map[string]any{"type": "boolean", "description": "初始化 git 仓库"},
		"reason": str("原因"),
	}, "root"), Summary: func(arguments map[string]any) string {
		return "在主机上新建项目目录 " + arg(arguments, "root") + " 并打开成工作区\n确认后，AI 可以直接在这个目录里写文件（每次改动前都会留快照，可撤销）"
	}, Run: d.wsCreate})
	if d.Operations != nil || d.definitions {
		tools = append(tools, ai.LocalTool{Name: "site_proxy", Risk: "L2", Description: "为工作区建立 nginx 站点：upstream 反向代理到后端端口（支持 WebSocket），或 staticDir 指向静态目录（工作区里的目录，或 ws_deploy 发布的 /var/www/<name>/current）。需要时先装 nginx，建好后从主机内访问检查。没有域名时 domain 填主机 IP，并换一个没被占用的 port。", Parameters: wsParams(map[string]any{
			"domain":    str("域名；没有域名时填主机 IP"),
			"port":      integer("监听端口，默认 80"),
			"upstream":  str("后端端口（如 3000）或地址（如 http://127.0.0.1:3000）"),
			"staticDir": str("静态目录：工作区相对路径，或 /var/www/<name>/current"),
			"reason":    str("原因，展示给用户"),
		}, "domain"), Prepare: d.prepareSite, Run: d.siteProxy})
	}
	if d.Exec != nil || d.definitions {
		tools = append(tools, ai.LocalTool{Name: "project_to_workspace", Risk: "L2", Description: "把面板里的项目（project_write 写的）导出成可以继续开发的代码：给 hostId+root 复制到主机上的一个空目录并打开成工作区；给 workspaceId 写进一个已打开的工作区（包括用户电脑上的本机文件夹），可用 dir 放进子目录，已有同名文件时不覆盖。项目变复杂、需要后端或要长期维护时用。", Parameters: object(map[string]any{
			"hostId":      str(hostIDHelp),
			"project":     str("项目名或 id"),
			"root":        str("主机上的空目录，如 /srv/apps/shop（导出到主机时）"),
			"workspaceId": str("已打开的工作区 ID（导出到它里面时，本机文件夹也可以）"),
			"dir":         str("给 workspaceId 时：放进工作区里的这个子目录，默认工作区根目录"),
			"owner":       str("文件属主（可选，如 deploy）；默认 root"),
			"reason":      str("原因"),
		}, "project"), Summary: func(arguments map[string]any) string {
			if arg(arguments, "workspaceId") != "" {
				where := "工作区"
				if dir := arg(arguments, "dir"); dir != "" {
					where += "的 " + dir + " 目录"
				}
				return "把项目「" + arg(arguments, "project") + "」的文件写进" + where + "（不覆盖已有文件）"
			}
			return "把项目「" + arg(arguments, "project") + "」复制到主机目录 " + arg(arguments, "root") + " 并打开成工作区"
		}, Run: d.projectToWorkspace})
	}
	return tools
}

// wsCreate makes an empty project folder on a host (optionally owned by a
// user and a git repository) and opens it, for a project that starts from
// nothing.
func (d *Deps) wsCreate(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil {
		return nil, ai.ErrUnavailable
	}
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	root, err := cleanWorkspaceRoot(arg(call.Arguments, "root"))
	if err != nil {
		return nil, err
	}
	if unsafeUnit.MatchString(root) {
		return nil, errors.New("目录路径里不要有空格、引号或 % $ ; 这类字符")
	}
	if err := d.linuxHostForAI(ctx, call, hostID); err != nil {
		return nil, err
	}
	if d.workspaceHost == nil {
		if err := d.requireLevel(call, hostID, hosts.LevelManage); err != nil {
			return nil, err
		}
	}
	if d.hostAccess(ctx, hostID) == ai.HostAIReadOnly {
		return nil, ai.ErrHostAIReadOnly
	}
	owner := arg(call.Arguments, "owner")
	if owner != "" && !ownerName.MatchString(owner) {
		return nil, errors.New("owner 不是有效的用户名")
	}
	script := sudoLine + "D=" + shQuote(root) + "\n" +
		"if [ -e \"$D\" ] && [ -n \"$($S ls -A \"$D\" 2>/dev/null)\" ]; then echo 'ERR 目录已存在且不是空的；用 ws_open 打开它'; exit 6; fi\n"
	if owner != "" {
		script += "id -u " + shQuote(owner) + " >/dev/null 2>&1 || { echo 'ERR 主机上没有用户 " + owner + "'; exit 6; }\n"
	}
	script += "$S mkdir -p -- \"$D\" && $S chmod 755 \"$D\" || { echo 'ERR 不能创建目录'; exit 6; }\n"
	if owner != "" {
		script += "$S chown " + shQuote(owner) + ": \"$D\"\n"
	}
	if git, _ := call.Arguments["git"].(bool); git {
		script += "if command -v git >/dev/null 2>&1; then cd \"$D\" && " + asOwner(owner, "cd "+shQuote(root)+" && git init -q") + " && echo GIT; fi\n"
	}
	script += "echo CREATED\n"
	var output string
	if d.workspaceRun != nil {
		result, err := d.workspaceRun(ctx, hostID, script)
		if err != nil {
			return nil, err
		}
		output = result.Output
	} else {
		if d.Exec == nil {
			return nil, ai.ErrUnavailable
		}
		result, err := d.Exec.RunRoot(ctx, d.user(call), hostID, script, 60*time.Second)
		if err != nil {
			return nil, err
		}
		output = result.Output
	}
	if line := strings.TrimSpace(output); strings.HasPrefix(line, "ERR ") {
		first, _, _ := strings.Cut(line, "\n")
		return nil, errors.New(strings.TrimPrefix(first, "ERR "))
	}
	if !strings.Contains(output, "CREATED") {
		return nil, fmt.Errorf("could not create the folder: %s", truncate(strings.TrimSpace(output), 300))
	}
	opened, err := d.wsOpen(ctx, ai.LocalCall{UserID: call.UserID, Role: call.Role, HostID: hostID, Arguments: map[string]any{"hostId": hostID, "root": root}})
	if err != nil {
		return nil, err
	}
	result := asMap(opened)
	result["created"] = root
	result["verified"] = true
	if ws, ok := result["workspace"].(ai.Workspace); ok && !ws.Writable {
		// The user approved making it, so the assistant may write in it.
		_ = d.AI.SetWorkspaceWritable(ctx, call.UserID, ws.ID, true)
		ws.Writable = true
		result["workspace"] = ws
	}
	return result, nil
}

// projectIntoWorkspace writes a panel project's files into an open
// workspace (a host folder or one on the user's computer), each as a tracked
// code_write that can be reverted. Nothing is written when a file exists.
func (d *Deps) projectIntoWorkspace(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil {
		return nil, ai.ErrUnavailable
	}
	w, err := d.changeWorkspace(ctx, call)
	if err != nil {
		return nil, err
	}
	project, err := d.AI.Project(ctx, call.UserID, arg(call.Arguments, "project"), true)
	if err != nil {
		return nil, err
	}
	if len(project.Files) == 0 {
		return nil, errors.New("this project has no files yet")
	}
	dir := strings.Trim(strings.ReplaceAll(arg(call.Arguments, "dir"), `\`, "/"), "/")
	calls := make([]ai.LocalCall, 0, len(project.Files))
	existing := []string{}
	for _, file := range project.Files {
		rel := strings.TrimLeft(file.Path, "/")
		if dir != "" {
			rel = dir + "/" + rel
		}
		arguments := map[string]any{"workspaceId": w.ws.ID, "path": rel, "content": file.Content}
		fileCall := ai.LocalCall{UserID: call.UserID, Role: call.Role, HostID: call.HostID, Arguments: arguments}
		target, err := newWorkspaceCall(w.ws, fileCall).target("path")
		if err != nil {
			return nil, fmt.Errorf("%s：%w", rel, err)
		}
		state, err := d.readWorkspaceFile(ctx, w, target)
		if err != nil {
			return nil, err
		}
		if state.exists || state.isDir {
			existing = append(existing, rel)
		}
		calls = append(calls, fileCall)
	}
	if len(existing) > 0 {
		if len(existing) > 8 {
			existing = append(existing[:8], "…")
		}
		return nil, fmt.Errorf("工作区里已有同名文件，没有写入任何文件：%s。换一个 dir 子目录，或先和用户确认", strings.Join(existing, "、"))
	}
	written := []string{}
	for _, fileCall := range calls {
		if _, err := d.codeWrite(ctx, fileCall); err != nil {
			return map[string]any{"written": written, "failed": arg(fileCall.Arguments, "path"), "error": err.Error(), "verified": false}, nil
		}
		written = append(written, arg(fileCall.Arguments, "path"))
	}
	d.auditChain(ctx, call, w.ws.HostID, "ai.project_to_workspace", w.ws.Root+"/"+dir, true, project.Name)
	return map[string]any{"workspaceId": w.ws.ID, "root": w.ws.Root, "dir": dir, "project": project.Name, "files": len(written), "written": written, "verified": true, "next": "用 ws_summary 看看项目结构；需要时用 ws_revert 撤销这些文件"}, nil
}
