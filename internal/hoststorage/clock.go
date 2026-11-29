package hoststorage

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A host's name, time zone and time synchronisation.

// Clock is what the system page shows about a host's identity and time.
type Clock struct {
	Hostname    string   `json:"hostname"`
	Static      string   `json:"static,omitempty"`
	Timezone    string   `json:"timezone"`
	LocalTime   string   `json:"localTime"`
	Epoch       int64    `json:"epoch"`
	NTP         bool     `json:"ntp"`
	Synced      bool     `json:"synced"`
	Service     string   `json:"service"` // chronyd, chrony, systemd-timesyncd, ntpd, ntp or none
	Active      bool     `json:"active"`
	Servers     []string `json:"servers"`
	Offset      string   `json:"offset,omitempty"`
	Timezones   []string `json:"timezones"`
	Timedatectl bool     `json:"timedatectl"`
}

const clockScript = `export LC_ALL=C
echo "__HOST__ $(hostname 2>/dev/null)"
tz=""
if command -v timedatectl >/dev/null 2>&1; then
  echo "__TDC__ yes"
  command -v hostnamectl >/dev/null 2>&1 && echo "__STATIC__ $(hostnamectl --static 2>/dev/null)"
  tz=$(timedatectl show -p Timezone --value 2>/dev/null)
  echo "__NTP__ $(timedatectl show -p NTP --value 2>/dev/null)"
  echo "__SYNCED__ $(timedatectl show -p NTPSynchronized --value 2>/dev/null)"
fi
if [ -z "$tz" ] && [ -L /etc/localtime ]; then tz=$(readlink /etc/localtime | sed 's#.*zoneinfo/##'); fi
if [ -z "$tz" ] && [ -f /etc/timezone ]; then tz=$(head -n 1 /etc/timezone); fi
echo "__TZ__ $tz"
echo "__TIME__ $(date '+%Y-%m-%dT%H:%M:%S%z')"
echo "__EPOCH__ $(date +%s)"
svc=none
active=no
for s in chronyd chrony systemd-timesyncd ntpd ntp ntpsec; do
  if systemctl is-active --quiet "$s" 2>/dev/null; then svc=$s; active=yes; break; fi
done
if [ "$svc" = none ]; then
  for s in chronyd chrony systemd-timesyncd ntpd ntp ntpsec; do
    if systemctl cat "$s.service" >/dev/null 2>&1; then svc=$s; break; fi
  done
fi
echo "__SERVICE__ $svc $active"
case "$svc" in
  chrony*)
    for f in /etc/chrony.conf /etc/chrony/chrony.conf /etc/chrony/sources.d/*.sources; do
      [ -f "$f" ] && grep -E '^(server|pool)[[:space:]]' "$f" | awk '{print "__SERVER__ " $2}'
    done
    command -v chronyc >/dev/null 2>&1 && chronyc tracking 2>/dev/null | awk -F': *' '/^System time/{print "__OFFSET__ " $2}'
    ;;
  systemd-timesyncd)
    for f in /etc/systemd/timesyncd.conf /etc/systemd/timesyncd.conf.d/*.conf; do
      [ -f "$f" ] && sed -n 's/^NTP=//p' "$f" | tr ' ' '\n' | sed '/^$/d; s/^/__SERVER__ /'
    done
    ;;
  ntp*)
    for f in /etc/ntp.conf /etc/ntpsec/ntp.conf; do
      [ -f "$f" ] && grep -E '^(server|pool)[[:space:]]' "$f" | awk '{print "__SERVER__ " $2}'
    done
    ;;
esac
if command -v timedatectl >/dev/null 2>&1; then
  timedatectl list-timezones 2>/dev/null | sed 's/^/__ZONE__ /'
elif [ -d /usr/share/zoneinfo ]; then
  (cd /usr/share/zoneinfo && find . -type f -name '[A-Z]*' | sed 's#^\./##' | grep -v '^posix/\|^right/' | sort | sed 's/^/__ZONE__ /')
fi
`

func parseClock(output string) Clock {
	clock := Clock{Servers: []string{}, Timezones: []string{}}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(strings.TrimLeft(line, "\r"), "\r")
		name, value, found := strings.Cut(line, " ")
		if !found || !strings.HasPrefix(name, "__") || !strings.HasSuffix(name, "__") {
			continue
		}
		value = strings.TrimSpace(value)
		switch name {
		case "__HOST__":
			clock.Hostname = value
		case "__STATIC__":
			clock.Static = value
		case "__TDC__":
			clock.Timedatectl = true
		case "__TZ__":
			clock.Timezone = value
		case "__NTP__":
			clock.NTP = value == "yes"
		case "__SYNCED__":
			clock.Synced = value == "yes"
		case "__TIME__":
			clock.LocalTime = value
		case "__EPOCH__":
			clock.Epoch, _ = strconv.ParseInt(value, 10, 64)
		case "__SERVICE__":
			service, active, _ := strings.Cut(value, " ")
			clock.Service, clock.Active = service, active == "yes"
		case "__SERVER__":
			if value != "" && !seen[value] {
				seen[value] = true
				clock.Servers = append(clock.Servers, value)
			}
		case "__OFFSET__":
			clock.Offset = value
		case "__ZONE__":
			if value != "" {
				clock.Timezones = append(clock.Timezones, value)
			}
		}
	}
	if clock.Service == "" {
		clock.Service = "none"
	}
	// Without timedatectl the running service is what keeps time.
	if !clock.Timedatectl {
		clock.NTP = clock.Active
	}
	return clock
}

// Clock reads a host's name, time zone and time synchronisation.
func (s *Service) Clock(ctx context.Context, user hosts.User, hostID string) (Clock, error) {
	if err := s.linuxOnly(user, hostID); err != nil {
		return Clock{}, err
	}
	output, err := s.run(ctx, user, hostID, clockScript, readTimeout)
	if err != nil {
		return Clock{}, err
	}
	return parseClock(output), nil
}

func (s *Service) linuxOnly(user hosts.User, hostID string) error {
	if s != nil && s.Run != nil && s.OS != nil {
		if osName, err := s.OS(user, hostID); err == nil && strings.Contains(strings.ToLower(osName), "windows") {
			return unsupported("主机名、时区和时间同步只支持 Linux 主机；Windows 请在系统设置里修改")
		}
	}
	return nil
}

var hostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// ValidHostname is an RFC 1123 host name.
func ValidHostname(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

var zonePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+){0,2}$`)

// ValidTimezone is shaped like an IANA zone name; the host checks it exists.
func ValidTimezone(zone string) bool {
	return zone == "UTC" || (zonePattern.MatchString(zone) && !strings.Contains(zone, ".."))
}

// ValidTimeServer is a host name or an IP address.
func ValidTimeServer(server string) bool {
	if ValidHostname(server) {
		return true
	}
	return regexp.MustCompile(`^[0-9A-Fa-f:.]{2,45}$`).MatchString(server) && strings.ContainsAny(server, ".:")
}

// SetHostname changes the host name, keeping it resolvable locally.
func (s *Service) SetHostname(ctx context.Context, user hosts.User, hostID, name string) (Result, error) {
	name = strings.TrimSpace(name)
	if !ValidHostname(name) {
		return Result{}, invalid("主机名只能由字母、数字和连字符组成，每段 1–63 个字符，不能以连字符开头或结尾")
	}
	if err := s.linuxOnly(user, hostID); err != nil {
		return Result{}, err
	}
	script := fmt.Sprintf(`set -e
name=%s
if command -v hostnamectl >/dev/null 2>&1; then
  hostnamectl set-hostname "$name"
else
  hostname "$name"
  printf '%%s\n' "$name" > /etc/hostname
fi
if ! grep -Eq "[[:space:]]$name([[:space:]]|\$)" /etc/hosts 2>/dev/null; then
  cp -p /etc/hosts /etc/hosts.sp-bak
  printf '127.0.1.1 %%s\n' "$name" >> /etc/hosts
  echo "__HOSTS__ /etc/hosts.sp-bak"
fi
echo "__DONE__ $(hostname)"
`, quote(name))
	output, err := s.run(ctx, user, hostID, script, changeTimeout)
	if err != nil {
		return Result{Output: clip(output, 2000)}, err
	}
	now, _ := marker(output, "__DONE__")
	if now != name {
		return Result{Output: clip(output, 2000)}, fmt.Errorf("%w: 主机名仍是 %s", ErrFailed, now)
	}
	result := Result{Message: "主机名已改为 " + name}
	if backup, found := marker(output, "__HOSTS__"); found {
		result.Backup = backup
	}
	return result, nil
}

// SetTimezone changes the host's time zone.
func (s *Service) SetTimezone(ctx context.Context, user hosts.User, hostID, zone string) (Result, error) {
	zone = strings.TrimSpace(zone)
	if !ValidTimezone(zone) {
		return Result{}, invalid("时区格式不对，例如 Asia/Shanghai")
	}
	if err := s.linuxOnly(user, hostID); err != nil {
		return Result{}, err
	}
	script := fmt.Sprintf(`zone=%s
if [ ! -f "/usr/share/zoneinfo/$zone" ]; then echo "__FAILED__ 主机上没有时区 $zone（缺少 tzdata？）"; exit 0; fi
if command -v timedatectl >/dev/null 2>&1; then
  timedatectl set-timezone "$zone" || { echo "__FAILED__ timedatectl 没能设置时区"; exit 0; }
else
  ln -sf "/usr/share/zoneinfo/$zone" /etc/localtime
  [ -f /etc/timezone ] && printf '%%s\n' "$zone" > /etc/timezone
fi
echo "__DONE__ $(date '+%%Y-%%m-%%d %%H:%%M:%%S %%Z')"
`, quote(zone))
	output, err := s.run(ctx, user, hostID, script, changeTimeout)
	if err != nil {
		return Result{Output: clip(output, 2000)}, err
	}
	now, _ := marker(output, "__DONE__")
	return Result{Message: "时区已改为 " + zone + "，现在是 " + now}, nil
}

// NTPChange turns time synchronisation on or off and, when Servers is not
// empty, points it at those servers.
type NTPChange struct {
	Enabled bool     `json:"enabled"`
	Servers []string `json:"servers"`
}

// SetNTP configures time synchronisation with whichever service the host has.
func (s *Service) SetNTP(ctx context.Context, user hosts.User, hostID string, change NTPChange) (Result, error) {
	servers := []string{}
	for _, server := range change.Servers {
		if server = strings.TrimSpace(server); server != "" {
			if !ValidTimeServer(server) {
				return Result{}, invalid("时间服务器 %s 不是有效的域名或 IP", server)
			}
			servers = append(servers, server)
		}
	}
	if len(servers) > 8 {
		return Result{}, invalid("最多 8 个时间服务器")
	}
	if err := s.linuxOnly(user, hostID); err != nil {
		return Result{}, err
	}
	enabled := "no"
	if change.Enabled {
		enabled = "yes"
	}
	// chrony refuses a comment after a directive and then does not start, so
	// the mark of the panel's servers is a line of its own.
	script := fmt.Sprintf(`servers="%s"
enabled=%s
svc=""
conf=""
for s in chronyd chrony systemd-timesyncd ntpd ntp ntpsec; do
  if systemctl cat "$s.service" >/dev/null 2>&1; then svc=$s; break; fi
done
if [ -z "$svc" ]; then
  if [ "$enabled" = yes ]; then echo "__UNSUPPORTED__ 主机上没有时间同步服务（chrony、systemd-timesyncd 或 ntpd），请先安装 chrony"; exit 0; fi
  echo "__DONE__ off"; exit 0
fi
if [ -n "$servers" ]; then
  case "$svc" in
    chrony*)
      conf=/etc/chrony.conf
      [ -f "$conf" ] || conf=/etc/chrony/chrony.conf
      cp -p "$conf" "$conf.sp-bak"
      sed -i -e '/^# server-panel: /{N;d;}' -e '/# server-panel$/d' -e 's/^\(server\|pool\)\([[:space:]]\)/# \1\2/' "$conf"
      [ -z "$(tail -c 1 "$conf")" ] || echo >> "$conf"
      for s in $servers; do printf '# server-panel: next line\nserver %%s iburst\n' "$s" >> "$conf"; done
      echo "__BACKUP__ $conf.sp-bak"
      ;;
    systemd-timesyncd)
      mkdir -p /etc/systemd/timesyncd.conf.d
      printf '[Time]\nNTP=%%s\n' "$servers" > /etc/systemd/timesyncd.conf.d/server-panel.conf
      ;;
    *)
      conf=/etc/ntp.conf
      [ -f "$conf" ] || conf=/etc/ntpsec/ntp.conf
      cp -p "$conf" "$conf.sp-bak"
      sed -i -e '/^# server-panel: /{N;d;}' -e '/# server-panel$/d' -e 's/^\(server\|pool\)\([[:space:]]\)/# \1\2/' "$conf"
      [ -z "$(tail -c 1 "$conf")" ] || echo >> "$conf"
      for s in $servers; do printf '# server-panel: next line\nserver %%s iburst\n' "$s" >> "$conf"; done
      echo "__BACKUP__ $conf.sp-bak"
      ;;
  esac
fi
if [ "$enabled" = yes ]; then
  [ "$svc" = systemd-timesyncd ] && command -v timedatectl >/dev/null 2>&1 && timedatectl set-ntp true 2>/dev/null
  systemctl enable "$svc" >/dev/null 2>&1
  ok=no
  if systemctl restart "$svc"; then sleep 1; systemctl is-active --quiet "$svc" && ok=yes; fi
  if [ "$ok" = no ]; then
    why=$(systemctl is-failed "$svc" 2>&1)
    if [ -n "$conf" ]; then
      cp -p "$conf.sp-bak" "$conf"
      systemctl restart "$svc" 2>/dev/null
      why="$why，已恢复原来的配置"
    fi
    echo "__FAILED__ $svc 没能启动：$why"; exit 0
  fi
else
  command -v timedatectl >/dev/null 2>&1 && timedatectl set-ntp false 2>/dev/null
  systemctl disable --now "$svc" >/dev/null 2>&1
fi
echo "__DONE__ $svc"
`, strings.Join(servers, " "), enabled)
	output, err := s.run(ctx, user, hostID, script, changeTimeout)
	if err != nil {
		return Result{Output: clip(output, 2000)}, err
	}
	service, _ := marker(output, "__DONE__")
	result := Result{Message: "时间同步已关闭"}
	if change.Enabled {
		result.Message = "时间同步已开启（" + service + "）"
	}
	if backup, found := marker(output, "__BACKUP__"); found {
		result.Backup = backup
	}
	return result, nil
}

// SyncNow asks the time service to correct the clock right away.
func (s *Service) SyncNow(ctx context.Context, user hosts.User, hostID string) (Result, error) {
	if err := s.linuxOnly(user, hostID); err != nil {
		return Result{}, err
	}
	script := `before=$(date +%s)
if command -v chronyc >/dev/null 2>&1 && chronyc tracking >/dev/null 2>&1; then
  chronyc -a burst 4/4 >/dev/null 2>&1
  sleep 5
  chronyc -a makestep >/dev/null 2>&1 || { echo "__FAILED__ chronyc makestep 失败"; exit 0; }
  echo "__OFFSET__ $(chronyc tracking 2>/dev/null | awk -F': *' '/^System time/{print $2}')"
elif systemctl is-active --quiet systemd-timesyncd 2>/dev/null; then
  systemctl restart systemd-timesyncd
  sleep 5
elif systemctl is-active --quiet ntpd 2>/dev/null || systemctl is-active --quiet ntp 2>/dev/null; then
  echo "__UNSUPPORTED__ ntpd 会自己逐步校准，不支持立即同步"; exit 0
else
  echo "__UNSUPPORTED__ 时间同步服务没有运行，请先开启时间同步"; exit 0
fi
echo "__DONE__ $(date '+%Y-%m-%d %H:%M:%S %Z')"
`
	output, err := s.run(ctx, user, hostID, script, time.Minute)
	if err != nil {
		return Result{Output: clip(output, 2000)}, err
	}
	now, _ := marker(output, "__DONE__")
	message := "已同步，现在是 " + now
	if offset, found := marker(output, "__OFFSET__"); found && offset != "" {
		message += "（偏差 " + offset + "）"
	}
	return Result{Message: message}, nil
}
