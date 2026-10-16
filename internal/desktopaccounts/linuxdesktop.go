package desktopaccounts

import (
	"context"
	"strings"
)

// A Linux RDP session (xrdp) runs whatever the account's ~/.xsession starts;
// without a desktop environment the session ends at once and the viewer
// stays black. The panel writes .xsession for its accounts and can install
// Xfce plus xrdp in the background.

const (
	installLog    = "/var/log/server-panel-desktop-install.log"
	installScript = "/root/server-panel-desktop-install.sh"
)

// sessionFunction defines write_session USER HOME: an .xsession starting the
// best desktop present (Xfce, MATE, GNOME), else a terminal window.
const sessionFunction = `write_session() {
  line=
  for s in xfce4-session mate-session gnome-session; do command -v "$s" >/dev/null 2>&1 && { line="exec $s"; break; }; done
  [ -n "$line" ] || { command -v xterm >/dev/null 2>&1 && line="exec xterm -geometry 140x45 -fa Monospace -fs 11"; }
  [ -n "$line" ] || return 0
  printf '#!/bin/sh\n%s\n' "$line" > "$2/.xsession" && chmod 755 "$2/.xsession" && chown "$1": "$2/.xsession"
}
`

// desktopProbe prints "desktop|<session or xterm or none>|<xrdp 0/1>" and
// "install|<running|done|failed|>|<last log line>".
const desktopProbe = `d=none
for s in xfce4-session mate-session gnome-session; do command -v "$s" >/dev/null 2>&1 && { d=$s; break; }; done
[ "$d" = none ] && command -v xterm >/dev/null 2>&1 && d=xterm
x=0; { command -v xrdp >/dev/null 2>&1 || [ -x /usr/sbin/xrdp ]; } && x=1
printf 'desktop|%s|%s\n' "$d" "$x"
st=
if pgrep -f ` + installScript + ` >/dev/null 2>&1; then st=running
elif [ -f ` + installLog + ` ]; then if grep -q __DONE__ ` + installLog + `; then st=done; else st=failed; fi; fi
printf 'install|%s|%s\n' "$st" "$(tail -n 1 ` + installLog + ` 2>/dev/null | tr '|' ' ' | cut -c1-200)"
`

// installBody installs Xfce, Chinese fonts and xrdp, then points every panel
// account at the new desktop. It runs detached and logs to installLog.
const installBody = `set -x
if command -v apt-get >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update && apt-get install -y xfce4 xfce4-terminal dbus-x11 xrdp xorgxrdp fonts-noto-cjk || exit 1
elif command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then
  P=$(command -v dnf || command -v yum)
  $P install -y epel-release || true
  $P groupinstall -y Xfce || $P install -y xfce4-session xfwm4 xfce4-panel xfdesktop xfce4-terminal Thunar || exit 1
  $P install -y xrdp xorgxrdp || $P install -y xrdp || exit 1
  $P install -y google-noto-sans-cjk-ttc-fonts || $P install -y wqy-microhei-fonts || true
else
  echo "no supported package manager"; exit 1
fi
command -v xfce4-session >/dev/null 2>&1 || { echo "xfce4-session missing after install"; exit 1; }
systemctl enable xrdp >/dev/null 2>&1; systemctl restart xrdp || exit 1
` + sessionFunction + `getent passwd | awk -F: '$5 == "` + tag + `" { print $1 " " $6 }' | while read -r u h; do write_session "$u" "$h"; done
echo __DONE__
`

type Desktop struct {
	Session      string `json:"session"` // xfce4-session, mate-session, gnome-session, xterm, none
	XRDP         bool   `json:"xrdp"`
	Install      string `json:"install,omitempty"` // running, done, failed
	InstallTail  string `json:"installTail,omitempty"`
	FullDesktop  bool   `json:"fullDesktop"`
	InstallAvail bool   `json:"installAvailable"`
}

func parseDesktop(output string) *Desktop {
	var desktop *Desktop
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), "|", 3)
		if len(fields) == 3 && fields[0] == "desktop" {
			if desktop == nil {
				desktop = &Desktop{}
			}
			desktop.Session, desktop.XRDP = fields[1], fields[2] == "1"
			desktop.FullDesktop = desktop.Session != "none" && desktop.Session != "xterm"
		}
		if len(fields) == 3 && fields[0] == "install" && desktop != nil {
			desktop.Install, desktop.InstallTail = fields[1], fields[2]
		}
	}
	if desktop != nil {
		desktop.InstallAvail = !desktop.FullDesktop || !desktop.XRDP
	}
	return desktop
}

// InstallDesktop starts the background install of Xfce and xrdp (Linux).
func (s *Service) InstallDesktop(ctx context.Context, hostID string) error {
	isWindows, err := s.windows(ctx, hostID)
	if err != nil {
		return err
	}
	if isWindows {
		return invalid("Windows 自带桌面，无需安装")
	}
	_, err = s.linux(ctx, hostID, `[ "$(id -u)" = 0 ] || { echo "__FAILED__ root"; exit 1; }
pgrep -f `+installScript+` >/dev/null 2>&1 && { echo __RUNNING__; exit 0; }
cat > `+installScript+` <<'SPEOF'
`+installBody+`SPEOF
nohup sh `+installScript+` > `+installLog+` 2>&1 < /dev/null &
echo __STARTED__`)
	return err
}
