#!/usr/bin/env bash
# Runs inside a throwaway VM (see run-vm.sh): the real install, upgrade,
# rollback and uninstall scripts, with a fake Docker and fake panel binaries,
# so nothing is downloaded and each failure can be provoked. /root holds
# release/ (an unpacked release), install.sh and deploy-new/ (the tree under
# test), fakepanel and drive.py. The last line is "passed N failed M".
[ -f /root/release/VERSION ] || { echo "run this through run-vm.sh" >&2; exit 2; }
cd /root
pass=0; fail=0
t() { local name=$1; shift; if "$@" >/dev/null 2>&1; then pass=$((pass+1)); echo "PASS $name"; else fail=$((fail+1)); echo "FAIL $name"; fi; }
systemctl disable --now docker docker.socket >/dev/null 2>&1
cat > /usr/local/bin/docker <<'E'
#!/bin/bash
case "$*" in
  *"pull -q"*) [ ! -f /root/nopull ] || { echo "pull refused"; exit 1; } ;;
  "image inspect"*) [ -f /root/haveimages ]; exit ;;
  "volume inspect"*) exit 1 ;;
  *"postgres --version"*) echo "postgres (PostgreSQL) 16.4" ;;
  *pg_dump*) echo dump ;;
  "ps "*) [ -f /root/dockerup ] && echo server-panel-postgres ;;
  *" up -d"*) touch /root/dockerup ;;
  "version"*) echo 27.0 ;;
esac
exit 0
E
chmod 755 /usr/local/bin/docker
[ "$(command -v docker)" = /usr/local/bin/docker ] || { echo "PATH does not prefer the fake"; exit 1; }
mk() { # NAME: a fake release
  rm -rf "$1"; cp -a "$SRC" "$1"; cp install.sh "$1/"; cp -a deploy-new/. "$1/deploy/"; (
  cd "$1" || exit 1
  cp /root/fakepanel server-panel; echo "$2" >> server-panel
  cat > server-panel-migrate <<'E'
#!/bin/bash
[ ! -f /root/nomigrate ] || case "$*" in *--schema*) exit 1;; esac
while [ $# -gt 0 ]; do [ "$1" = --backup-output ] && echo dump > "$2"; shift; done; exit 0
E
  cat > server-panel-admin <<'E'
#!/bin/bash
F=/var/lib/server-panel/fake-admin
[ ! -f $F ] || { [ "$1" = create-first-admin ] || echo "admin already exists"; exit 0; }
if [ "$1" = create-first-admin ]; then echo "$2" > $F; echo OneTimeValue1; else echo "$PANEL_ADMIN_USER" > $F; printf %s "$PANEL_ADMIN_PASSWORD" | sha256sum >> $F; echo "admin bootstrapped"; fi
E
  cp server-panel-migrate server-panelctl; chmod 755 server-panel*
  sed -i "s/$OLDV/$2/g" VERSION release-manifest.json web/static/frontend-manifest.json web/static/react/frontend-manifest.json
  h=$(sha256sum server-panel | cut -c1-64); sed -i "s/\"binaryHash\":\"[0-9a-f]*\"/\"binaryHash\":\"$h\"/" release-manifest.json
  sha256sum $(awk '{print $2}' SHA256SUMS) > S && mv S SHA256SUMS; relist ); }
relist() { rm -f PACKAGE.sha256*; find . -type f ! -name 'PACKAGE.sha256*' -printf '%P\0' | LC_ALL=C sort -z | xargs -0 sha256sum > /root/list; { echo "# Server Panel package"; cat /root/list; } > PACKAGE.sha256; }
SRC=/root/release; OLDV=$(cat "$SRC/VERSION")
mk r1 v1.2.0-aaaaaaaa-r1; mk r2 v1.2.0-aaaaaaaa-r2
clean() { bash r1/install.sh --uninstall --purge -y > clean.log 2>&1; rm -f dockerup nopull nomigrate; }
rm -f /data/panel/mine
clean
t "purge leaves nothing" bash -c '! ls -d /opt/server-panel /var/lib/server-panel /etc/server-panel /etc/server-panel.env /data/panel/app /srv/sp/app 2>/dev/null | grep .'
t "purge leaves no mounts" bash -c '! mount | grep server-panel'

pgrep -f 'http.server 3000' >/dev/null || (setsid python3 -m http.server 3000 --bind 127.0.0.1 >/dev/null 2>&1 </dev/null &)
sleep 1
echo 'Sim"pw $1\end9' > pw
I() { (cd "$1" && shift && bash install.sh "$@") > out.log 2>&1; }
# errors that must change nothing
for a in "--dir /etc/x" "--dir rel" "--port 22" "--port 99999" "--admin-user root"; do t "refuses $a" bash -c "cd r1; ! bash install.sh -y $a"; done
t "refuses without a terminal" bash -c 'cd r1; ! setsid bash install.sh </dev/null'
t "refusals changed nothing" test ! -e /etc/server-panel
t "weak password refused" bash -c 'echo short > wp; cd r1; ! bash install.sh -y --admin-password-file ../wp'
# failing half-way, then continuing
touch nopull; t "image download failure is reported" bash -c 'cd r1; ! bash install.sh -y --dir /data/panel --port 443 --admin-user boss --admin-password-file ../pw > ../out.log 2>&1'
t "failure shows the log" grep -q "pull refused" out.log; rm -f nopull
touch nomigrate; t "migration failure is reported" bash -c 'cd r1; ! bash install.sh -y --admin-password-file ../pw'; rm -f nomigrate
t "the next run continues" I r1 -y --admin-password-file ../pw; tail -22 out.log
t "kept the chosen values" grep -qx "INSTALL_DIR=/data/panel" /etc/server-panel/install.conf
t "notes reach the screen" grep -q "· " out.log
t "HTTPS on 443" curl -ksSf https://127.0.0.1:443/health
t "local port moved off 3000" grep -q '^PANEL_V4_BIND=127.0.0.1:3001' /etc/server-panel.env
t "prometheus follows the port" grep -q 127.0.0.1:3001 /opt/server-panel/deps/prometheus.yml
t "admin name" grep -qx boss /var/lib/server-panel/fake-admin
t "admin password exact" grep -q "$(head -1 pw | tr -d '\n' | sha256sum | cut -c1-64)" /var/lib/server-panel/fake-admin
t "password not in the log" bash -c '! grep -rqF "Sim\"pw" /var/log/server-panel-install.log /etc/server-panel /etc/server-panel.env'
t "log and env private" bash -c '[ "$(stat -c %a /var/log/server-panel-install.log /etc/server-panel.env | sort -u)" = 600 ]'
t "data really in the directory" test -f /data/panel/data/fake-admin -a -e /data/panel/app/current
t "database directory" grep -q PANEL_PG_DATA=/data/panel/postgres /etc/server-panel-deps.env
t "kernel parameter raised" bash -c '[ "$(cat /proc/sys/fs/inotify/max_user_instances)" -ge 512 ]'
for u in server-panel-backup.timer server-panel-local-agent.path server-panel-rollback.path server-panel-upgrade.path; do t "$u active" systemctl is-active "$u"; done
t "recovery enabled" systemctl is-enabled server-panel-upgrade-recover.service
t "marker removed" test ! -e /etc/server-panel/install-incomplete
t "panel not root" bash -c '[ "$(ps -o user= -p $(systemctl show -p MainPID --value server-panel) | tr -d " ")" = server-panel ] || [ "$(ps -o user= -p $(systemctl show -p MainPID --value server-panel))" = "server-+" ]'
t "same version is left alone" bash -c 'cd r1; bash install.sh -y | grep -q r1'
# recordings and stored backups: a weekly bundle of their own
V=/var/lib/server-panel; O=$V/panel-backups; BK=/opt/server-panel/current/deploy/panel-backup.sh; RS=/opt/server-panel/current/deploy/panel-restore.sh
install -d -o server-panel -g server-panel -m 700 $V/recordings $V/data $V/data/backups
echo one > $V/recordings/a.cast; echo two > "$V/data/backups/b c.tar.gz"; chown -R server-panel:server-panel $V/recordings $V/data
t "backup" bash $BK
F=$(ls $O/panel-files-*.tar.gz 2>/dev/null)
t "files bundle" test -s "$F" -a -s "$F.json" -a "$(stat -c %U:%G:%a "$F")" = root:server-panel:640
t "files bundle digest" grep -q "$(sha256sum "$F" | cut -c1-64)" "$F.json"
t "files status" grep -q '"ok":true' $O/files.json
t "main backup still reported" bash -c 'grep -q "\"ok\":true" '$O'/last.json && ls '$O'/panel-backup-*.tar.gz'
sleep 1
t "backup again" bash $BK
t "packed once a week" test "$(echo $O/panel-files-*.tar.gz)" = "$F"
t "files verify" bash $RS --verify-only "$F"
rm -f $V/recordings/a.cast; echo mine > "$V/data/backups/b c.tar.gz"; cp "$F" /root/files.tar.gz
t "files restore" bash $RS --yes /root/files.tar.gz
t "lost file is back" test "$(cat $V/recordings/a.cast)" = one -a "$(stat -c %U "$V/recordings/a.cast")" = server-panel
t "present file is kept" grep -qx mine "$V/data/backups/b c.tar.gz"
rm -rf $V/recordings
t "files restore without the folder" bash $RS --yes /root/files.tar.gz
t "folder is the panel's" test "$(stat -c %U $V/recordings)" = server-panel -a -s $V/recordings/a.cast
mkdir bad; tar -C bad -xzf files.tar.gz; echo changed > bad/recordings/a.cast; tar -C bad -czf bad.tar.gz .
t "changed bundle is refused" bash -c "! bash $RS --yes /root/bad.tar.gz"
rm -rf bad; mkdir bad; tar -C bad -xzf files.tar.gz; ln -s /etc bad/recordings/l; tar -C bad -czf bad.tar.gz .; rm -rf bad
t "links are refused" bash -c "! bash $RS --yes /root/bad.tar.gz && test ! -e $V/recordings/l"
touch -d '8 days ago' "$F"; sleep 1
t "over the limit" env PANEL_FILES_MAX_MB=-1 bash $BK
t "over the limit is said" bash -c 'grep -q "\"ok\":false" '$O'/files.json && grep -q "\"ok\":true" '$O'/last.json && test -f '"$F"
sleep 1
t "next week" bash $BK
t "only the newest stays" test "$(ls $O/panel-files-*.tar.gz | wc -l)" = 1 -a ! -e "$F" -a ! -e "$F.json"
t "nothing half-done left" bash -c '! ls '$O'/*.partial /var/tmp/server-panel-backup.* 2>/dev/null | grep .'
# The fixtures' backup must not look like one made for the next upgrade.
rm -rf $O/panel-files-* $O/files.json $V/recordings $V/data/backups files.tar.gz bad.tar.gz
# upgrade
export PANEL_UPGRADE_SMOKE=off
t "upgrade to r2" I r2 -y; tail -4 out.log
t "r2 is current" grep -q r2 /opt/server-panel/current/VERSION
t "port kept after upgrade" curl -ksSf https://127.0.0.1:443/health
t "rollback" bash /opt/server-panel/libexec/rollback.sh
t "r1 is current again" grep -q r1 /opt/server-panel/current/VERSION
# uninstall keeping data, then again
t "uninstall keeps data" bash r1/install.sh --uninstall
t "services gone" bash -c '! systemctl is-active server-panel && test ! -e /etc/systemd/system/server-panel.service && test -f /data/panel/data/fake-admin && test -f /etc/server-panel.env'
t "installing again" I r1 -y; tail -18 out.log
t "reused admin is said" grep -q "沿用" out.log
touch /data/panel/mine
[ "${1:-}" = keep ] && { echo "passed $pass failed $fail"; exit; }
clean
t "purge keeps other files" test -f /data/panel/mine
t "purge removes the rest" bash -c '! ls -d /data/panel/app /data/panel/data /etc/server-panel.env /opt/server-panel 2>/dev/null | grep .'
rm -f /data/panel/mine
# default directory, one-time password, interactive with mistakes
t "interactive install" bash -c 'cd r1; sed "s#/srv/sp#/opt/server-panel#; s/'"'443'"'/'"'8444'"'/; s/(.内核参数？.,.y.),//" ../drive.py > ../d2.py; python3 -u ../d2.py > ../out.log 2>&1; grep -q "^exit 0" ../out.log || ! tail -40 ../out.log'
tail -60 out.log
t "one-time password shown" grep -q OneTimeValue1 out.log
t "one-time password not logged" bash -c '! grep -q OneTimeValue1 /var/log/server-panel-install.log'
t "default dir has no mounts" bash -c '! mountpoint -q /opt/server-panel'
t "lite skips the others" bash -c '! grep -q GUACD_ADDR /etc/server-panel.env'
t "HTTPS on 8444" curl -ksSf https://127.0.0.1:8444/health
clean
t "purge after the default dir" bash -c '! ls -d /opt/server-panel /var/lib/server-panel /etc/server-panel.env 2>/dev/null | grep .'
# the package's own checks; with the images there, nothing needs the network
touch haveimages
C() { (cd r1 && bash install.sh --check "$@") > check.log 2>&1; }
H() { grep -q "$1" check.log; }
t "check passes here" C
t "unsigned is said" H "没有签名"
t "check gives a result" H "检测结果：可以安装"
t "check changes nothing" bash -c '! ls -d /opt/server-panel /etc/server-panel /etc/server-panel.env 2>/dev/null | grep .'
t "check in English" bash -c 'cd r1; bash install.sh --check --lang en | grep -q "it can be installed"'
echo x >> r1/web/static/react/index.html; mv r1/deploy/uninstall.sh r1/deploy/u
t "a changed package is refused" bash -c 'cd r1; ! bash install.sh -y > ../check.log 2>&1'
t "the changed file is named" H "^ *web/static/react/index.html$"
t "the missing file is named" H "deploy/uninstall.sh (missing)"
t "nothing was touched" test ! -e /etc/server-panel
mv r1/deploy/u r1/deploy/uninstall.sh
t "--no-verify goes on" C --no-verify
(cd r1 && relist)
head -c 64 /dev/urandom > r1/PACKAGE.sha256.sig
t "a wrong signature is refused" bash -c 'cd r1; ! bash install.sh -y > ../check.log 2>&1 && grep -q "签名不正确" ../check.log'
if [ -f release/PACKAGE.sha256.sig ]; then
  cp -a release r3
  t "the real release's signature" bash -c 'cd r3; bash install.sh --check > ../check.log 2>&1; grep -q "官方签名正确" ../check.log'
  sed -i 's/^\(.*\)  VERSION$/\1  VERSIOn/' r3/PACKAGE.sha256
  t "a changed list is refused" bash -c 'cd r3; ! bash install.sh --check > ../check.log 2>&1 && grep -q "签名不正确" ../check.log'
  rm -rf r3
fi
(cd r1 && relist)
# the server's checks
port=8443; (setsid python3 -m http.server $port --bind 127.0.0.1 >port.log 2>&1 </dev/null &); sleep 4
curl -s -o /dev/null http://127.0.0.1:8443/; cat port.log; C; cat check.log; t "a taken port is said" H "面板端口 8443 已被占用"; pkill -f "http.server $port"
mkdir -p /www/server/panel; C; t "another panel is said" H "其他面板：宝塔"; rm -rf /www/server/panel; rmdir /www/server /www 2>/dev/null
mv /usr/local/bin/docker /root/docker.fake; printf '#!/bin/sh\necho podman version 4\n' > /usr/local/bin/docker; chmod 755 /usr/local/bin/docker
t "podman as docker is refused" bash -c 'cd r1; ! bash install.sh --check > ../check.log 2>&1 && grep -q Podman ../check.log'
mv /root/docker.fake /usr/local/bin/docker
T=$(date +%s); timedatectl set-ntp false 2>/dev/null; date -s '2020-01-01 00:00' >/dev/null; C; date -s "@$T" >/dev/null
t "a wrong clock is said" H "系统时间"
rm -f haveimages; ip route add blackhole default metric 1; sysctl -qw net.ipv6.conf.all.disable_ipv6=1
t "no network fails the check" bash -c 'cd r1; ! bash install.sh --check > ../check.log 2>&1 && grep -q "容器镜像 下载不了" ../check.log'
cat check.log
ip route del blackhole default metric 1; sysctl -qw net.ipv6.conf.all.disable_ipv6=0
echo "passed $pass failed $fail"
