package market

// The Linux remote desktop (Xfce + xrdp) is installed as a market job so it
// gets the market's package handling: the EL release mapping for EPEL
// (Alibaba Cloud Linux, Anolis, OpenCloudOS…), EPEL repair, the vault
// mirror for end-of-life CentOS, a retry after a repository fix, and a
// detached transient unit that survives the panel's connection.

// DesktopJob is the job that installs the Linux remote desktop.
const DesktopJob = "desktop-xrdp-install"

const desktopBody = `stage desktop
[ "$(id -u)" = 0 ] || fail "需要 root 权限 / root is required"
step "安装远程桌面（Xfce + xrdp）：$OSID $OSVER，$FAMILY，$PM / installing Xfce + xrdp"
case "$FAMILY" in
debian)
  pkg_install xfce4 xfce4-terminal dbus-x11 xrdp
  pkg_try xorgxrdp
  pkg_run fonts-noto-cjk || pkg_try fonts-wqy-microhei
  # xrdp reads its TLS key through the ssl-cert group on Debian/Ubuntu.
  getent group ssl-cert >/dev/null 2>&1 && usermod -a -G ssl-cert xrdp 2>/dev/null
  ;;
rhel)
  enable_epel
  step "安装 Xfce 桌面 / installing Xfce"
  if [ "$PM" = dnf ]; then
    pkg_run '@xfce-desktop' || pkg_run '@Xfce' || pkg_install xfce4-session xfwm4 xfce4-panel xfdesktop xfce4-settings xfce4-terminal Thunar
  else
    pkg_run '@xfce' || pkg_run '@Xfce' || pkg_install xfce4-session xfwm4 xfce4-panel xfdesktop xfce4-settings xfce4-terminal Thunar
  fi
  pkg_try dbus-x11
  step "安装 xrdp / installing xrdp"
  pkg_install xrdp
  pkg_try xorgxrdp
  # Xvnc is xrdp's fallback display server where xorgxrdp is missing.
  pkg_try tigervnc-server
  pkg_run google-noto-sans-cjk-ttc-fonts || pkg_try wqy-microhei-fonts
  ;;
*) fail "不支持的系统 / unsupported system: $OSID ($PM)" ;;
esac
command -v xfce4-session >/dev/null 2>&1 || command -v startxfce4 >/dev/null 2>&1 || { tail -n 30 "$WORK/packages.log"; fail "Xfce 安装后仍找不到 xfce4-session / xfce4-session is missing after the install"; }
{ command -v xrdp >/dev/null 2>&1 || [ -x /usr/sbin/xrdp ]; } || { tail -n 30 "$WORK/packages.log"; fail "xrdp 安装失败 / xrdp is missing after the install"; }

step "配置 xrdp / configuring xrdp"
X=/etc/xrdp/xrdp.ini
if [ -f "$X" ]; then
  [ -f "$X.sp-orig" ] || cp -p "$X" "$X.sp-orig"
  # Pick the display server that is really there: Xorg through xorgxrdp,
  # else Xvnc. A wrong first choice leaves the viewer black.
  SESSION=Xvnc
  ls /usr/lib64/xorg/modules/libxorgxrdp.so /usr/lib/xorg/modules/libxorgxrdp.so /usr/lib/*/xorg/modules/libxorgxrdp.so >/dev/null 2>&1 && SESSION=Xorg
  if [ "$SESSION" = Xvnc ] && ! command -v Xvnc >/dev/null 2>&1; then SESSION=Xorg; fi
  info "display server: $SESSION"
  sed -i -e 's/^max_bpp=.*/max_bpp=24/' -e 's/^tcp_nodelay=.*/tcp_nodelay=true/' -e 's/^#*tcp_keepalive=.*/tcp_keepalive=true/' "$X"
  if grep -q '^autorun=' "$X"; then sed -i "s/^autorun=.*/autorun=$SESSION/" "$X"; else sed -i "/^\[Globals\]/a autorun=$SESSION" "$X"; fi
fi
# Debian/Ubuntu only let console users start X unless told otherwise.
[ -f /etc/X11/Xwrapper.config ] && sed -i 's/^allowed_users=.*/allowed_users=anybody/' /etc/X11/Xwrapper.config
# Without this, an xrdp session asks for a password to "create a color
# managed device" right after signing in.
if [ -d /etc/polkit-1/rules.d ]; then
  printf '%s\n' 'polkit.addRule(function(action, subject) { if (action.id.indexOf("org.freedesktop.color-manager.") == 0) { return polkit.Result.YES; } });' > /etc/polkit-1/rules.d/45-server-panel-xrdp-colord.rules
fi

step "启动 xrdp / starting xrdp"
systemctl daemon-reload 2>/dev/null
systemctl enable xrdp >/dev/null 2>&1; systemctl enable xrdp-sesman >/dev/null 2>&1
systemctl restart xrdp-sesman >/dev/null 2>&1
systemctl restart xrdp || { journalctl -u xrdp -u xrdp-sesman -n 30 --no-pager 2>/dev/null; fail "xrdp 启动失败 / xrdp failed to start"; }
wait_port 3389 20 || { journalctl -u xrdp -n 30 --no-pager 2>/dev/null; fail "xrdp 没有在 3389 端口监听 / xrdp is not listening on 3389"; }
info "xrdp is listening on 3389"
`

// DesktopInstallScript is the job script installing Xfce and xrdp; after
// runs once both are in place (it points the panel's accounts at the new
// desktop). The script prints __DONE__ when everything succeeded.
func DesktopInstallScript(after string) string {
	return "#!/bin/sh\nAPP='desktop'; V='xfce'; LINE='xfce'; JOB=" + quote(DesktopJob) + "; OP='install'; KIND='system'\n" + prelude + desktopBody + after + "\necho __DONE__\n"
}

// DesktopJobDir is where the desktop job keeps its log and exit code.
func DesktopJobDir() string { return jobDir(DesktopJob) }
