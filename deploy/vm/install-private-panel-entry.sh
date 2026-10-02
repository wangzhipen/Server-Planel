#!/usr/bin/env sh
# Stable private-LAN entry for the isolated Panel. No firewall or main Release changes.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
[ "$(id -u)" = 0 ] || exit 1
command -v nginx >/dev/null
WORKER=nginx
id "$WORKER" >/dev/null 2>&1 || WORKER=nobody
id "$WORKER" >/dev/null
ROOT=/etc/server-panel/vmlab-private-entry
UNIT=/etc/systemd/system/server-panel-vmlab-private-entry.service
UPSTREAM_PORT=${PANEL_UPSTREAM_PORT:-3000}
case "$UPSTREAM_PORT" in
  ''|*[!0-9]*) echo 'PANEL_UPSTREAM_PORT must be a loopback TCP port.' >&2; exit 1 ;;
esac
[ "$UPSTREAM_PORT" -ge 1 ] && [ "$UPSTREAM_PORT" -le 65535 ] || { echo 'PANEL_UPSTREAM_PORT is outside the valid range.' >&2; exit 1; }
command -v curl >/dev/null
curl --silent --show-error --fail --max-time 5 "http://127.0.0.1:$UPSTREAM_PORT/health" >/dev/null || {
  echo "Panel health check failed at 127.0.0.1:$UPSTREAM_PORT; private entry was not changed." >&2
  exit 1
}
for parent in /etc/server-panel "$ROOT" "$UNIT"; do
  [ ! -L "$parent" ] || { echo 'Entry path contains a symlink.' >&2; exit 1; }
  if [ -e "$parent" ]; then
    [ "$(stat -c %u "$parent")" = 0 ]
    [ -z "$(find "$parent" -maxdepth 0 -perm /022 -print)" ]
  fi
done
if [ -f "$ROOT/nginx.conf" ]; then
  grep -qx '# server-panel-vmlab-private-entry-v1' "$ROOT/nginx.conf"
fi
if [ -f "$UNIT" ]; then grep -q 'server-panel-vmlab-private-entry-v1' "$UNIT"; fi
mkdir -p "$ROOT"
chmod 0755 "$ROOT"
printf 'user %s;\n' "$WORKER" > "$ROOT/nginx.conf.new"
cat >> "$ROOT/nginx.conf.new" <<'CONF'
# server-panel-vmlab-private-entry-v1
pid /run/server-panel-vmlab-private-entry/nginx.pid;
error_log stderr warn;
events { worker_connections 256; }
http {
  access_log off;
  client_body_temp_path /run/server-panel-vmlab-private-entry/body;
  proxy_temp_path /run/server-panel-vmlab-private-entry/proxy;
  map $http_upgrade $connection_upgrade { default upgrade; '' close; }
  server {
    listen 192.168.64.126:3302;
    server_name _;
    allow 192.168.64.0/24;
    deny all;
    client_max_body_size 128m;
    location / {
      proxy_pass http://127.0.0.1:@UPSTREAM_PORT@;
      proxy_http_version 1.1;
      proxy_set_header Host $http_host;
      proxy_set_header X-Forwarded-For $remote_addr;
      proxy_set_header X-Forwarded-Proto $scheme;
      proxy_set_header Upgrade $http_upgrade;
      proxy_set_header Connection $connection_upgrade;
      proxy_buffering off;
      proxy_read_timeout 300s;
    }
  }
}
CONF
cat > "$ROOT/entry.service.new" <<'UNITFILE'
# server-panel-vmlab-private-entry-v1
[Unit]
Description=Server Panel isolated private LAN entry
After=network-online.target server-panel.service
Wants=network-online.target server-panel.service
[Service]
Type=simple
RuntimeDirectory=server-panel-vmlab-private-entry
ExecStart=/usr/sbin/nginx -c /etc/server-panel/vmlab-private-entry/nginx.conf -g "daemon off;"
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
NoNewPrivileges=yes
PrivateTmp=yes
ProtectHome=yes
ProtectSystem=strict
ReadWritePaths=/run/server-panel-vmlab-private-entry
ExecStartPre=/usr/bin/install -d -m 0700 -o @WORKER@ /run/server-panel-vmlab-private-entry/body /run/server-panel-vmlab-private-entry/proxy
[Install]
WantedBy=multi-user.target
UNITFILE
sed -i "s/@WORKER@/$WORKER/g; s/@UPSTREAM_PORT@/$UPSTREAM_PORT/g" "$ROOT/nginx.conf.new" "$ROOT/entry.service.new"
mkdir -p /run/server-panel-vmlab-private-entry/body /run/server-panel-vmlab-private-entry/proxy
chown "$WORKER" /run/server-panel-vmlab-private-entry/body /run/server-panel-vmlab-private-entry/proxy
chmod 0700 /run/server-panel-vmlab-private-entry/body /run/server-panel-vmlab-private-entry/proxy
nginx -t -c "$ROOT/nginx.conf.new"
[ ! -f "$ROOT/nginx.conf" ] || cp -p "$ROOT/nginx.conf" "$ROOT/nginx.conf.rollback"
[ ! -f "$UNIT" ] || cp -p "$UNIT" "$ROOT/entry.service.rollback"
mv "$ROOT/nginx.conf.new" "$ROOT/nginx.conf"
mv "$ROOT/entry.service.new" "$UNIT"
systemctl daemon-reload
if ! systemctl restart server-panel-vmlab-private-entry.service; then
  [ ! -f "$ROOT/nginx.conf.rollback" ] || cp -p "$ROOT/nginx.conf.rollback" "$ROOT/nginx.conf"
  [ ! -f "$ROOT/entry.service.rollback" ] || cp -p "$ROOT/entry.service.rollback" "$UNIT"
  systemctl daemon-reload
  if [ -f "$ROOT/entry.service.rollback" ]; then systemctl restart server-panel-vmlab-private-entry.service || echo "Previous private entry restart failed" >&2; fi
  exit 1
fi
systemctl enable server-panel-vmlab-private-entry.service
systemctl is-active --quiet server-panel-vmlab-private-entry.service
echo 'PRIVATE_ENTRY=http://192.168.64.126:3302/app/vmlab'
