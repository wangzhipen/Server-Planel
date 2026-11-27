package market

import (
	"fmt"
	"sort"
	"strings"
)

// basePreflight is the common start of compose and stack installs.
func basePreflight(b *strings.Builder, req Req) {
	fmt.Fprintf(b, "MIN_MEM=%d; MIN_DISK=%d\n", req.MinMemoryMB, req.MinDiskMB)
	b.WriteString(`stage preflight
step "预检 / preflight: $APP $V ($KIND) — $(uname -sr), ${PRETTY_NAME:-$OSID $OSVER}"
[ "$(id -u)" = 0 ] || fail "需要 root 权限 / root is required"
`)
	if len(req.Arch) > 0 {
		b.WriteString(`case "$A" in ` + strings.Join(req.Arch, "|") + `) ;; *) fail "不支持的 CPU 架构 $(uname -m) / unsupported architecture";; esac` + "\n")
	}
	b.WriteString(`MEM=$(awk '/MemTotal/{print int($2/1024)}' /proc/meminfo); [ $((MEM * 10)) -ge $((MIN_MEM * 9)) ] || fail "内存不足：需要 ${MIN_MEM} MB，当前 ${MEM} MB / not enough memory"
mkdir -p "$BASE" "$DATAROOT"; FREE=$(df -Pm "$DATAROOT" | awk 'NR==2{print $4}'); [ "$FREE" -ge "$MIN_DISK" ] || fail "磁盘空间不足：需要 ${MIN_DISK} MB，剩余 ${FREE} MB / not enough disk space"
info "memory ${MEM} MB, free disk ${FREE} MB, ${NPROC} CPU"
`)
}

// composeTools finds Docker and Compose; a stopped daemon is started.
const composeTools = `command -v docker >/dev/null 2>&1 || fail "未安装 Docker：请先安装依赖「Docker CE」 / Docker is not installed: install Docker CE first"
if [ $HAS_SYSTEMD = 1 ] && ! systemctl is-active docker >/dev/null 2>&1; then info "starting docker"; systemctl start docker || fail "Docker 服务无法启动 / docker does not start"; fi
docker info >/dev/null 2>&1 || fail "Docker 守护进程没有响应 / the Docker daemon is not answering"
if docker compose version >/dev/null 2>&1; then DC="docker compose"; elif command -v docker-compose >/dev/null 2>&1; then DC="docker-compose"; else fail "缺少 Docker Compose：请重新安装依赖「Docker CE」（含 Compose 插件） / Docker Compose is missing"; fi
PROJ="sp-$APP"
`

const composeHelpers = `USED_PORTS=" "
pick_port(){ p=$2; prev=$(eval "printf '%s' \"\${$1:-}\""); [ -n "$prev" ] && p=$prev
  while port_taken "$p" || case "$USED_PORTS" in *" $p "*) true;; *) false;; esac; do p=$((p+1)); done
  USED_PORTS="$USED_PORTS$p "; eval "$1=$p"; }
set_env(){ f="$PREFIX/.env"; grep -v "^$1=" "$f" > "$f.tmp" 2>/dev/null; printf '%s=%s\n' "$1" "$2" >> "$f.tmp"; mv -f "$f.tmp" "$f"; chmod 600 "$f"; }
cred(){ umask 077; printf '%s\n' "$*" >> "$DATA/credentials.txt"; umask 022; }
project_states(){ docker ps -a --filter "label=com.docker.compose.project=$PROJ" --format '{{.Names}} {{.State}}' 2>/dev/null; }
# Registry probes are ordering hints, not permission to discard a source:
# Docker's daemon may use a proxy or mirror the shell cannot reach directly.
registry_order(){
  _SP_READY=""; _SP_LATE=""; _SP_SEEN=" "
  for _SP_R in ${SP_HUB:-} docker.m.daocloud.io/ dockerproxy.net/; do
    [ -n "$_SP_R" ] || continue
    case "$_SP_R" in *[!A-Za-z0-9._:/-]*) continue;; esac
    case "$_SP_R" in */) ;; *) _SP_R="${_SP_R}/";; esac
    case "$_SP_SEEN" in *" $_SP_R "*) continue;; esac
    _SP_SEEN="$_SP_SEEN$_SP_R "
    if ! command -v curl >/dev/null 2>&1; then _SP_READY="$_SP_READY $_SP_R"; continue; fi
    _SP_CODE=$(curl --connect-timeout 3 --max-time 8 --retry 0 -sS -o /dev/null -w '%{http_code}' "https://${_SP_R%/}/v2/" 2>/dev/null) || _SP_CODE=000
    case "$_SP_CODE" in 200|401) _SP_READY="$_SP_READY $_SP_R";; *) _SP_LATE="$_SP_LATE $_SP_R";; esac
  done
  printf '%s\n' "$_SP_READY - $_SP_LATE"
}
`

func composeInstallScript(e Entry, line Line, version, job string) string {
	c := e.recipe.compose
	req := e.Effective(line)
	var b strings.Builder
	b.WriteString(scriptHeader(e, version, line.ID, job, "install"))
	basePreflight(&b, req)
	b.WriteString("stage resolving_dependencies\n" + composeTools + composeHelpers)
	b.WriteString(`info "$(docker --version); $($DC version 2>/dev/null | head -n1)"
for old in "$BASE/$APP"/*/docker-compose.yml; do [ -f "$old" ] || continue; ( cd "$(dirname "$old")" && $DC -p "$PROJ" down >/dev/null 2>&1 ); info "stopped the previous $APP containers"; done
stage configuring
mkdir -p "$PREFIX" "$DATA"; chmod 755 "$DATAROOT" "$DATAROOT/$APP" 2>/dev/null
ENVF="$DATA/.sp-env"; [ -f "$ENVF" ] && { . "$ENVF"; info "reusing the passwords and ports of the previous install"; }
SP_TZ=$(timedatectl show -p Timezone --value 2>/dev/null); [ -n "$SP_TZ" ] || SP_TZ=$(cat /etc/timezone 2>/dev/null); [ -n "$SP_TZ" ] || SP_TZ=Asia/Shanghai
SP_TOKEN=${SP_TOKEN:-$(head -c 48 /dev/urandom | base64 | tr -d '\n=+/' | cut -c1-44)}
SP_DATA="$DATA"; SP_HUB=${SP_HUB:-}; SP_GHCR=${SP_GHCR:-ghcr.io/}
`)
	vars := []string{"SP_TZ", "SP_TOKEN", "SP_DATA", "SP_HUB", "SP_GHCR"}
	for i := 1; i <= c.Secrets; i++ {
		fmt.Fprintf(&b, "SP_PW%d=${SP_PW%d:-$(gen_password)}\n", i, i)
		vars = append(vars, fmt.Sprintf("SP_PW%d", i))
	}
	for i, p := range c.Ports {
		fmt.Fprintf(&b, "pick_port SP_PORT%d %d\n", i+1, p.Default)
		vars = append(vars, fmt.Sprintf("SP_PORT%d", i+1))
	}
	if len(c.Ports) > 0 {
		b.WriteString(`PORT=$SP_PORT1` + "\n")
	}
	b.WriteString("umask 077; : > \"$ENVF\"\n")
	for _, v := range vars {
		fmt.Fprintf(&b, "printf '%%s=%%s\\n' %s \"$%s\" >> \"$ENVF\"\n", v, v)
	}
	b.WriteString("cp -f \"$ENVF\" \"$PREFIX/.env\"; umask 022\n")
	owners := make([]string, 0, len(c.Owners))
	for dir := range c.Owners {
		owners = append(owners, dir)
	}
	sort.Strings(owners)
	for _, dir := range owners {
		fmt.Fprintf(&b, "mkdir -p \"$DATA/%s\"; chown -R %s \"$DATA/%s\"\n", dir, c.Owners[dir], dir)
	}
	b.WriteString("cat > \"$PREFIX/docker-compose.yml\" <<'SPCOMPOSE'\n" + c.YAML + "SPCOMPOSE\n")
	// Compose v1 reads a file without "version" as the legacy format.
	b.WriteString(`[ "$DC" = docker-compose ] && sed -i '1i version: "2.4"' "$PREFIX/docker-compose.yml"` + "\n")
	b.WriteString(`rm -f "$DATA/credentials.txt"` + "\n")
	if len(c.Creds) > 0 {
		b.WriteString("umask 077; cat > \"$DATA/credentials.txt\" <<SPCRED\n" + strings.Join(c.Creds, "\n") + "\nSPCRED\numask 022\n")
	}
	if c.Prepare != "" {
		b.WriteString(c.Prepare + "\n")
	}
	b.WriteString(`info "compose file: $PREFIX/docker-compose.yml"
stage downloading
TO=""; command -v timeout >/dev/null 2>&1 && TO="timeout -k 10 1800"
PULLED=no
REGISTRIES=$(registry_order)
info "registry order: $REGISTRIES"
for H in $REGISTRIES; do [ "$H" = - ] && H=""
  case "$H" in *daocloud*) G=ghcr.m.daocloud.io/;; *) G=ghcr.io/;; esac
  set_env SP_HUB "$H"; set_env SP_GHCR "$G"
  info "pulling images via ${H:-Docker Hub (with daemon registry mirrors)}"
  ( cd "$PREFIX" && exec $TO $DC -p "$PROJ" pull ) > "$WORK/pull.log" 2>&1 &
  pp=$!; ps_=0; _SP_LAST=-1; _SP_IDLE=0
  while kill -0 $pp 2>/dev/null; do
    sleep 3; ps_=$((ps_ + 3))
    _SP_BYTES=$(wc -c < "$WORK/pull.log" 2>/dev/null) || _SP_BYTES=0
    if [ "$_SP_BYTES" = "$_SP_LAST" ]; then _SP_IDLE=$((_SP_IDLE + 3)); else _SP_IDLE=0; _SP_LAST=$_SP_BYTES; fi
    if [ "$_SP_IDLE" -ge 90 ]; then
      warn "registry made no progress for 90s; switching source"
      kill -TERM "$pp" 2>/dev/null || true
      sleep 2
      kill -KILL "$pp" 2>/dev/null || true
      break
    fi
    [ $((ps_ % 30)) = 0 ] && info "... ${ps_}s"
  done
  if wait $pp; then PULLED=yes; SP_HUB=$H; SP_GHCR=$G; break; fi
  tail -n 5 "$WORK/pull.log"; warn "pull via ${H:-Docker Hub} failed, trying the next registry"
done
[ "$PULLED" = yes ] || fail "镜像下载失败：所有镜像源都不可用，请检查主机网络或 Docker 镜像加速配置 / image pull failed from every registry"
sed -i -e "s|^SP_HUB=.*|SP_HUB=$SP_HUB|" -e "s|^SP_GHCR=.*|SP_GHCR=$SP_GHCR|" "$ENVF"
info "images ready: $(cd "$PREFIX" && $DC -p "$PROJ" config 2>/dev/null | sed -n 's/^ *image: //p' | tr '\n' ' ')"
stage starting
( cd "$PREFIX" && $DC -p "$PROJ" up -d ) >> "$WORK/up.log" 2>&1 || { tail -n 30 "$WORK/up.log"; fail "容器启动失败 / the containers did not start"; }
info "containers started"
stage health_check
`)
	wait := c.Wait
	if wait == 0 {
		wait = 120
	}
	web := len(c.Ports) > 0 && c.Ports[0].Web
	fmt.Fprintf(&b, "WAIT=%d; WEB=%t; HPATH=%s\n", wait, web, quote(c.Path))
	b.WriteString(`info "waiting for the app to come up (up to ${WAIT}s)"
i=0; READY=no; BAD=0
while [ $i -lt "$WAIT" ]; do
  ST=$(project_states); DOWN=$(printf '%s\n' "$ST" | awk '$2!="running"' | grep -c .)
  if [ "$DOWN" = 0 ] && [ -n "$ST" ]; then BAD=0
    if [ "$WEB" = true ]; then CODE=$(curl -s -o /dev/null -m 5 -w '%{http_code}' "http://127.0.0.1:$SP_PORT1$HPATH" 2>/dev/null); case "$CODE" in 2??|3??|401|403|404) READY=yes;; esac
    else [ $i -ge 10 ] && READY=yes; fi
  else BAD=$((BAD + 1)); fi
  [ "$READY" = yes ] && break
  [ "$BAD" -ge 12 ] && break
  sleep 5; i=$((i+5))
done
if [ "$READY" != yes ]; then
  printf '%s\n' "$(project_states)"
  if [ -n "$(project_states | awk '$2!="running"')" ]; then ( cd "$PREFIX" && $DC -p "$PROJ" logs --tail 40 ) 2>&1 | tail -n 60; fail "容器没有正常运行，请查看上面的日志 / a container is not running, see the logs above"; fi
  warn "容器已运行，但应用仍在初始化，稍后再打开访问地址 / the containers run but the app is still starting"
else info "the app is up"; fi
`)
	if c.After != "" {
		b.WriteString(c.After + "\n")
	}
	b.WriteString(`stage verifying_runtime
printf '%s\n' "$(project_states)" | while read -r n s; do info "$n: $s"; done
VER_OUT="$V"
result version "$V"; result dir "$PREFIX"; result data "$DATA"; result compose "$PREFIX/docker-compose.yml"
`)
	if web {
		b.WriteString(`result url "http://{host}:$SP_PORT1$HPATH"` + "\n")
	}
	if len(c.Ports) > 0 {
		var ports []string
		for i, p := range c.Ports {
			ports = append(ports, fmt.Sprintf("$SP_PORT%d %s", i+1, p.Zh))
		}
		b.WriteString(`result port "` + strings.Join(ports, "，") + `"` + "\n")
	}
	b.WriteString(`[ -s "$DATA/credentials.txt" ] && result secret "$DATA/credentials.txt"
{ printf 'app=%s\nversion=%s\nline=%s\nkind=%s\ndir=%s\nservice=\nport=%s\ninstalled=%s\nreported=%s\ncompose=%s\n' "$APP" "$V" "$LINE" "$KIND" "$PREFIX" "$PORT" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "docker $V" "$PROJ"; } > "$STATE/installed/$APP@$V"
chmod 644 "$STATE/installed/$APP@$V"
step "完成 / done"
`)
	return b.String()
}

func composeUninstallScript(e Entry, line Line, version, job string, purge bool) string {
	var b strings.Builder
	b.WriteString(scriptHeader(e, version, line.ID, job, "uninstall"))
	fmt.Fprintf(&b, "PURGE=%t\n", purge)
	b.WriteString(`stage preflight
[ "$(id -u)" = 0 ] || fail "需要 root 权限 / root is required"
REC="$STATE/installed/$APP@$V"
[ -f "$REC" ] || [ -d "$PREFIX" ] || fail "$APP $V 未通过软件市场安装 / $APP $V is not installed by the market"
step "卸载 / uninstall: $APP $V"
stage installing
PROJ="sp-$APP"; DC=""
if docker compose version >/dev/null 2>&1; then DC="docker compose"; elif command -v docker-compose >/dev/null 2>&1; then DC="docker-compose"; fi
if [ -n "$DC" ] && [ -f "$PREFIX/docker-compose.yml" ]; then
  if [ "$PURGE" = true ]; then ( cd "$PREFIX" && $DC -p "$PROJ" down --remove-orphans --volumes --rmi all ) >>"$WORK/uninstall.log" 2>&1 || ( cd "$PREFIX" && $DC -p "$PROJ" down --remove-orphans --volumes ) >>"$WORK/uninstall.log" 2>&1
  else ( cd "$PREFIX" && $DC -p "$PROJ" down --remove-orphans ) >>"$WORK/uninstall.log" 2>&1; fi
  info "containers removed"
elif command -v docker >/dev/null 2>&1; then
  for id in $(docker ps -aq --filter "label=com.docker.compose.project=$PROJ" 2>/dev/null); do docker rm -f "$id" >/dev/null 2>&1; done; info "containers removed"
fi
rm -rf "$PREFIX"; rmdir "$BASE/$APP" 2>/dev/null; info "removed $PREFIX"
if [ "$PURGE" = true ]; then rm -rf "$DATA"; rmdir "$(dirname "$DATA")" 2>/dev/null; info "removed data $DATA"; elif [ -d "$DATA" ]; then info "kept data $DATA (reinstalling reuses it, including passwords)"; result data "$DATA"; fi
rm -f "$REC"
stage verifying_runtime
result removed "$APP $V"
step "完成 / done"
`)
	return b.String()
}

// componentVersion is the version a stack installs for one component: the
// newest known-good version of its line.
func componentVersion(c Component) (Entry, string, error) {
	e, ok := index[c.App]
	if !ok {
		return Entry{}, "", ErrUnknownApp
	}
	for _, l := range e.Lines {
		if l.ID == c.Line && len(l.Fallback) > 0 {
			return *e, l.Fallback[0], nil
		}
	}
	return Entry{}, "", ErrInvalidVersion
}

const stackHelpers = `rec(){ f=$(ls -1 "$STATE/installed/$1@"* 2>/dev/null | sort -V | tail -n1); [ -n "$f" ] && sed -n "s/^$2=//p" "$f" | head -n1; }
has_app(){ ls "$STATE/installed/$1@"* >/dev/null 2>&1; }
run_component(){ name=$1; file=$2; rm -f "$WORK/c.rc" "$WORK/c.err"
  ( sh "$file"; echo $? > "$WORK/c.rc" ) 2>&1 | while IFS= read -r l; do
    case "$l" in
    "@@STAGE "*) ;;
    "@@RESULT "*) printf '@@RESULT %s.%s\n' "$name" "${l#@@RESULT }" ;;
    "@@ERROR "*) printf 'WARN: %s\n' "${l#@@ERROR }"; printf '%s\n' "${l#@@ERROR }" > "$WORK/c.err" ;;
    *) printf '%s\n' "$l" ;;
    esac
  done
  [ "$(cat "$WORK/c.rc" 2>/dev/null)" = 0 ] || fail "组件 $name 安装失败：$(cat "$WORK/c.err" 2>/dev/null) / component $name failed"; }
`

func stackInstallScript(e Entry, line Line, version, job string) (string, error) {
	var b strings.Builder
	b.WriteString(scriptHeader(e, version, line.ID, job, "install"))
	basePreflight(&b, e.Effective(line))
	b.WriteString(stackHelpers)
	b.WriteString("stage resolving_dependencies\nOWNED=\"\"\n")
	for _, c := range e.Components {
		ce, _ := index[c.App]
		fmt.Fprintf(&b, "has_app %s && info %s\n", quote(c.App), quote("已安装 "+ce.Name+"，直接复用 / reusing the installed "+ce.Name))
	}
	b.WriteString("stage installing\n")
	for i, c := range e.Components {
		ce, v, err := componentVersion(c)
		if err != nil {
			return "", err
		}
		script, err := InstallScript(c.App, v, job)
		if err != nil {
			return "", err
		}
		// Plain text in a quoted here-document: the launch command gzips the
		// whole job, and base64 here would defeat that compression.
		delimiter := "SP_COMPONENT_" + strings.ToUpper(strings.ReplaceAll(c.App, "-", "_")) + "_EOF"
		if strings.Contains(script, delimiter) {
			return "", fmt.Errorf("component script for %s contains its delimiter", c.App)
		}
		if !strings.HasSuffix(script, "\n") {
			script += "\n"
		}
		fmt.Fprintf(&b, "if ! has_app %s; then\n", quote(c.App))
		fmt.Fprintf(&b, "  step %s\n", quote(fmt.Sprintf("组件 %d/%d：%s %s（%s） / component %d/%d: %s %s", i+1, len(e.Components), ce.Name, v, c.Role, i+1, len(e.Components), ce.Name, v)))
		fmt.Fprintf(&b, "  cat > \"$WORK/c-%s.sh\" <<'%s' || fail \"cannot write the component script\"\n%s%s\n", c.App, delimiter, script, delimiter)
		fmt.Fprintf(&b, "  run_component %s \"$WORK/c-%s.sh\"; OWNED=\"$OWNED %s@%s\"\nfi\n", quote(c.App), c.App, c.App, v)
		if c.App == "jdk" {
			// Later components look Java up among installed JDKs.
			b.WriteString("JAVA_HOME=\"\"\n")
		}
	}
	b.WriteString("stage configuring\nstep \"组装环境 / wiring the stack\"\n" + e.recipe.Glue + "\n")
	var names []string
	for _, c := range e.Components {
		names = append(names, c.App)
	}
	b.WriteString(`stage verifying_runtime
COMPS=""; for a in ` + strings.Join(names, " ") + `; do COMPS="${COMPS:+$COMPS, }$a $(rec "$a" version)"; done
VER_OUT="$V"; result version "$V"; result components "$COMPS"
[ -n "$PORT" ] && result port "$PORT"
{ printf 'app=%s\nversion=%s\nline=%s\nkind=%s\ndir=%s\nservice=%s\nport=%s\ninstalled=%s\nreported=%s\nowned=%s\n' "$APP" "$V" "$LINE" "$KIND" "$DATAROOT/www/$APP" "$SERVICES" "$PORT" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$COMPS" "$OWNED"; } > "$STATE/installed/$APP@$V"
chmod 644 "$STATE/installed/$APP@$V"
step "完成 / done"
`)
	return b.String(), nil
}

func stackUninstallScript(e Entry, line Line, version, job string, purge bool) string {
	var b strings.Builder
	b.WriteString(scriptHeader(e, version, line.ID, job, "uninstall"))
	fmt.Fprintf(&b, "PURGE=%t\n", purge)
	b.WriteString(stackHelpers)
	b.WriteString(`stage preflight
[ "$(id -u)" = 0 ] || fail "需要 root 权限 / root is required"
REC="$STATE/installed/$APP@$V"; [ -f "$REC" ] || fail "$APP 未通过软件市场安装 / $APP is not installed by the market"
step "卸载环境 / uninstall stack: $APP"
stage installing
` + e.recipe.Unglue + `
if [ "$PURGE" = true ]; then rm -rf "$DATAROOT/www/$APP"; info "removed $DATAROOT/www/$APP"; fi
COMPS=$(sed -n 's/^reported=//p' "$REC" 2>/dev/null)
rm -f "$REC"
info "组件（$COMPS）仍保留，可在已安装列表中分别卸载 / components are kept; uninstall them one by one if you no longer need them"
stage verifying_runtime
result removed "$APP"
result note "组件保留，可在「已安装」中单独卸载"
result noteEn "Components are kept; uninstall them separately under Installed"
step "完成 / done"
`)
	return b.String()
}
