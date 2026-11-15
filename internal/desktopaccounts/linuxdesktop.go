package desktopaccounts

import (
	"context"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/market"
)

// A Linux RDP session (xrdp) runs whatever the account's ~/.xsession starts;
// without a desktop environment the session ends at once and the viewer
// stays black. The panel writes .xsession for its accounts and can install
// Xfce plus xrdp in the background.

// The install runs as the software market's desktop job; its directory
// holds the log and, once finished, the exit code.
var installDir = market.DesktopJobDir()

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
var desktopProbe = `d=none
for s in xfce4-session mate-session gnome-session; do command -v "$s" >/dev/null 2>&1 && { d=$s; break; }; done
[ "$d" = none ] && command -v xterm >/dev/null 2>&1 && d=xterm
x=0; { command -v xrdp >/dev/null 2>&1 || [ -x /usr/sbin/xrdp ]; } && x=1
printf 'desktop|%s|%s\n' "$d" "$x"
J=` + installDir + `; st=; line=
if [ -f "$J/log" ]; then
  if [ ! -f "$J/exit" ]; then st=running; line=$(grep '^==> ' "$J/log" | tail -n 1 | cut -c5-)
  elif grep -q __DONE__ "$J/log"; then st=done
  else st=failed; line=$(grep '^@@ERROR ' "$J/log" | tail -n 1 | cut -c9-); [ -n "$line" ] || line=$(grep -v '^\s*$' "$J/log" | tail -n 1); fi
fi
printf 'install|%s|%s\n' "$st" "$(printf '%s' "$line" | tr '|' ' ' | cut -c1-240)"
`

// installAfter points every panel account at the new desktop once Xfce and
// xrdp are installed (the install itself is market.DesktopInstallScript).
// The Agent reports the host's desktop when it connects, so it is restarted
// (without waiting) to report the new RDP listener; otherwise the remote
// desktop page kept saying "no graphical session" after the install (r391
// optimisation 12). The job runs in its own unit and is not stopped by it.
const installAfter = sessionFunction + `getent passwd | awk -F: '$5 == "` + tag + `" { print $1 " " $6 }' | while read -r u h; do write_session "$u" "$h"; done
` + agentReconnect

const agentReconnect = `command -v systemctl >/dev/null 2>&1 && systemctl --no-block try-restart server-panel-agent.service server-panel-v4-agent.service >/dev/null 2>&1
:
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
	launch, err := market.LaunchCommand(market.DesktopInstallScript(installAfter), market.DesktopJob)
	if err != nil {
		return err
	}
	_, err = s.linux(ctx, hostID, `[ "$(id -u)" = 0 ] || { echo "__FAILED__ root"; exit 1; }
J=`+installDir+`
[ -f "$J/log" ] && [ ! -f "$J/exit" ] && { echo __RUNNING__; exit 0; }
`+launch)
	return err
}
