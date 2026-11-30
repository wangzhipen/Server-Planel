#!/usr/bin/env bash
# install.sh - first-time installation of the V8 Server Panel.
#
# Layout created:
#   /opt/server-panel/current  -> releases/<release>
#   /opt/server-panel/releases/<release>/   (panel, agent, web/)
#   /opt/server-panel/backup/
#   /opt/server-panel/config/
#   /var/lib/server-panel/data/             (application data; business state is PostgreSQL)
#   /var/log/server-panel/
#   /etc/server-panel.env                   (secrets, mode 600)
#
# Secrets are NEVER written into this script or the code base; they live only in
# /etc/server-panel.env which is generated once with safe defaults.
set -euo pipefail

RELEASE=${RELEASE:-development}
BASE=/opt/server-panel
DATA=/var/lib/server-panel
LOG=/var/log/server-panel
ENV_FILE=/etc/server-panel.env
PANEL_BIN=${PANEL_BIN:-./server-panel}
AGENT_BIN=${AGENT_BIN:-./server-panel-agent}
DOCKER_BROKER_BIN=${DOCKER_BROKER_BIN:-./server-panel-docker-broker}
PANELCTL_BIN=${PANELCTL_BIN:-./server-panelctl}
PANEL_MIGRATE_BIN=${PANEL_MIGRATE_BIN:-./server-panel-migrate}
PANEL_ADMIN_BIN=${PANEL_ADMIN_BIN:-./server-panel-admin}
RELEASE_CHECKSUMS=${RELEASE_CHECKSUMS:-./SHA256SUMS}
POSTGRES_SCHEMA=${POSTGRES_SCHEMA:-./internal/migration/postgres_schema.sql}
VM_EXECUTOR_BIN=${VM_EXECUTOR_BIN:-./server-panel-vm-executor}
VM_EXECUTOR_INSTALLER=${VM_EXECUTOR_INSTALLER:-./deploy/agent/install-vm-executor.sh}
VM_EXECUTOR_UNIT=${VM_EXECUTOR_UNIT:-./deploy/systemd/server-panel-vm-executor.service}
INSTALL_VM_EXECUTOR=${INSTALL_VM_EXECUTOR:-0}
WEB_DIR=${WEB_DIR:-./web}
# The panel's local port (PANEL_V4_BIND in the environment file, 3000 unless
# the installer found it taken).
PANEL_LOCAL_PORT=$(sed -n 's/^PANEL_V4_BIND=.*:\([0-9][0-9]*\)$/\1/p' "$ENV_FILE" 2>/dev/null | tail -n 1)
PANEL_LOCAL_PORT=${PANEL_LOCAL_PORT:-3000}
HEALTH_URL=${HEALTH_URL:-http://127.0.0.1:$PANEL_LOCAL_PORT/health}
READY_URL=${READY_URL:-http://127.0.0.1:$PANEL_LOCAL_PORT/ready}
PG_DUMP_BIN=${PG_DUMP_BIN:-}

[ "$(id -u)" -eq 0 ] || { echo "Run as root." >&2; exit 1; }

# Minimum: 2 CPU cores and 4 GB of memory (the panel, PostgreSQL and
# Prometheus together). Below it the panel installs, but warns: a 2 GB host
# froze under package installs before (docs/delivery-optimization-plan 2.11).
# The kernel reports a little under the installed memory, hence 3500 MB.
below_minimum() {
  cores=$(nproc 2>/dev/null || echo 0)
  mem_mb=$(awk '/^MemTotal:/ {print int($2 / 1024)}' /proc/meminfo 2>/dev/null || echo 0)
  case "$cores" in ''|*[!0-9]*) cores=0 ;; esac
  case "$mem_mb" in ''|*[!0-9]*) mem_mb=0 ;; esac
  if [ "$cores" -lt 2 ] || [ "$mem_mb" -lt 3500 ]; then
    echo "WARNING: this machine has $cores CPU core(s) and $mem_mb MB of memory; the panel needs at least 2 cores and 4 GB." >&2
    echo "WARNING: it will install, but may be slow or run out of memory under load. 警告：低于最低配置（2 核 4 GB）。" >&2
    return 0
  fi
  return 1
}
below_minimum || true
[ ! -e "$BASE/current" ] && [ ! -L "$BASE/current" ] || { echo "an installation already exists; use upgrade.sh instead of install.sh" >&2; exit 1; }
[ -d "$WEB_DIR" ] || { echo "web directory not found: $WEB_DIR" >&2; exit 1; }
[ -f "$WEB_DIR/static/react/index.html" ] || { echo "React frontend missing: $WEB_DIR/static/react/index.html" >&2; exit 1; }
[ -f "$WEB_DIR/static/generated/api-contract.js" ] || { echo "generated API contract missing" >&2; exit 1; }
[ -x "$PANEL_MIGRATE_BIN" ] || { echo "PostgreSQL schema migrator missing or not executable: $PANEL_MIGRATE_BIN" >&2; exit 1; }
[ -x "$DOCKER_BROKER_BIN" ] || { echo "restricted Docker broker missing or not executable: $DOCKER_BROKER_BIN" >&2; exit 1; }
[ -f "$RELEASE_CHECKSUMS" ] || { echo "release checksums missing: $RELEASE_CHECKSUMS" >&2; exit 1; }
sha256sum -c "$RELEASE_CHECKSUMS"
[ -f "$POSTGRES_SCHEMA" ] || { echo "PostgreSQL schema missing: $POSTGRES_SCHEMA" >&2; exit 1; }
case "$INSTALL_VM_EXECUTOR" in 0|1) ;; *) echo "INSTALL_VM_EXECUTOR must be 0 or 1" >&2; exit 1;; esac
if [ "$INSTALL_VM_EXECUTOR" = 1 ]; then
  [ -x "$VM_EXECUTOR_BIN" ] || { echo "VM executor binary missing or not executable: $VM_EXECUTOR_BIN" >&2; exit 1; }
  [ -f "$VM_EXECUTOR_INSTALLER" ] || { echo "VM executor installer missing: $VM_EXECUTOR_INSTALLER" >&2; exit 1; }
  [ -f "$VM_EXECUTOR_UNIT" ] || { echo "VM executor systemd unit missing: $VM_EXECUTOR_UNIT" >&2; exit 1; }
fi

# V1.1 requires the supported PostgreSQL runtime. Never fall back to a bundled
# or local SQLite database, and fail before changing the installation layout
# when the operator has not supplied a PostgreSQL DSN.
CONFIGURED_DATABASE_URL=${PANEL_DATABASE_URL:-}
if [ -f "$ENV_FILE" ]; then
  STORED_DATABASE_URL=$(sed -n 's/^PANEL_DATABASE_URL=//p' "$ENV_FILE" | tail -n 1)
  if [ -n "$CONFIGURED_DATABASE_URL" ] && [ "$CONFIGURED_DATABASE_URL" != "$STORED_DATABASE_URL" ]; then
    echo "PANEL_DATABASE_URL conflicts with the existing environment file" >&2
    exit 1
  fi
  CONFIGURED_DATABASE_URL=$STORED_DATABASE_URL
fi
case "$CONFIGURED_DATABASE_URL" in
  postgres://*|postgresql://*) ;;
  *) echo "PANEL_DATABASE_URL must be a PostgreSQL URI; install does not bundle a database" >&2; exit 1 ;;
esac
case "$CONFIGURED_DATABASE_URL" in
  *$'\n'*|*$'\r'*) echo "PANEL_DATABASE_URL must be a single line" >&2; exit 1 ;;
esac

echo "== Server Panel ${RELEASE} install =="

case "$RELEASE" in (*[!A-Za-z0-9._-]*|'') echo "invalid release name" >&2; exit 1;; esac

# --- system users ---------------------------------------------------------
id -u server-panel      >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin server-panel
id -u server-panel-agent >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin server-panel-agent

# --- directory skeleton ----------------------------------------------------
for release_root in "$BASE" "$BASE/releases"; do
  [ ! -L "$release_root" ] || { echo "release root must not be a symlink: $release_root" >&2; exit 1; }
done
install -d -o root -g root -m 755 "$BASE" "$BASE/releases" "$BASE/backup" "$BASE/config"
chown root:root "$BASE" "$BASE/releases"
chmod 755 "$BASE" "$BASE/releases"
install -d -o server-panel -g server-panel -m 750 "$DATA" "$DATA/data" "$LOG"
# server-panel.service lists this in ReadWritePaths; systemd refuses to start
# the unit when it is missing.
install -d -o root -g server-panel -m 750 /etc/server-panel

# Preserve an existing data file when an installation is being re-run.
STAMP=$(date +%Y%m%d-%H%M%S)
INSTALL_BACKUP="$BASE/backup/install-$STAMP"
install -d -m 750 "$INSTALL_BACKUP"
if [ -f "$DATA/data/v4-panel.db" ]; then
  cp -p "$DATA/data/v4-panel.db" "$INSTALL_BACKUP/v4-panel.db"
fi

# PostgreSQL remains the sole business-data store. Preserve the configured
# database before applying the candidate's idempotent schema; never migrate
# when a verifiable backup cannot be written.
if [ -z "$PG_DUMP_BIN" ]; then
  # The containerised client of deploy/deps/setup.sh first: it matches the server.
  for candidate in /opt/server-panel/deps/postgresql/*/bin/pg_dump /usr/pgsql-15/bin/pg_dump; do
    if [ -x "$candidate" ]; then PG_DUMP_BIN=$candidate; break; fi
  done
  PG_DUMP_BIN=${PG_DUMP_BIN:-$(command -v pg_dump || true)}
fi
[ -n "$PG_DUMP_BIN" ] && [ -x "$PG_DUMP_BIN" ] || { echo "pg_dump is required before PostgreSQL schema migration" >&2; exit 1; }
# The migrator hands libpq the connection through the environment, so the
# password never appears in pg_dump's arguments.
PANEL_DATABASE_URL="$CONFIGURED_DATABASE_URL" "$PANEL_MIGRATE_BIN" --timeout=10m --backup-output "$INSTALL_BACKUP/server-panel.postgres.dump" --pg-dump "$PG_DUMP_BIN"
[ -s "$INSTALL_BACKUP/server-panel.postgres.dump" ] || { echo "PostgreSQL backup is empty; refusing to install" >&2; exit 1; }

REL_DIR="$BASE/releases/$RELEASE"
install -d -m 755 "$REL_DIR"
install -m 755 "$PANEL_BIN" "$REL_DIR/server-panel"
install -m 755 "$AGENT_BIN" "$REL_DIR/server-panel-agent"
install -m 755 "$DOCKER_BROKER_BIN" "$REL_DIR/server-panel-docker-broker"
for arm in server-panel-agent-arm64 server-panel-docker-broker-arm64; do
  if [ -f "./$arm" ]; then install -m 755 "./$arm" "$REL_DIR/$arm"; fi
done
install -m 644 "$RELEASE_CHECKSUMS" "$REL_DIR/SHA256SUMS"
install -m 755 "$PANELCTL_BIN" "$REL_DIR/server-panelctl"
install -m 755 "$PANEL_MIGRATE_BIN" "$REL_DIR/server-panel-migrate"
if [ -x "$PANEL_ADMIN_BIN" ]; then install -m 755 "$PANEL_ADMIN_BIN" "$REL_DIR/server-panel-admin"; fi
if [ -f ./server-panel-agent.exe ]; then install -m 644 ./server-panel-agent.exe "$REL_DIR/server-panel-agent.exe"; fi
if [ -f ./release-manifest.json ]; then install -m 644 ./release-manifest.json "$REL_DIR/release-manifest.json"; fi
if [ -x "$VM_EXECUTOR_BIN" ]; then install -m 755 "$VM_EXECUTOR_BIN" "$REL_DIR/server-panel-vm-executor"; fi
# The scripts and units the running panel and its root helpers use: Agent
# installers, backup and restore, the Docker broker and the VM executor.
for dir in agent systemd vm; do
  install -d -m 755 "$REL_DIR/deploy/$dir"
  cp -r "deploy/$dir/." "$REL_DIR/deploy/$dir/"
done
for script in panel-backup panel-restore rollback panel-rollback panel-upgrade; do
  install -m 755 "deploy/$script.sh" "$REL_DIR/deploy/$script.sh"
done
find "$REL_DIR/deploy" -name '*.sh' -exec chmod 755 {} +
# The Windows client, served at /desktop/. A release built without it has none.
if [ -f ./desktop/ServerPanel.exe ] && [ -f ./desktop/update.json ]; then
  install -d -m 755 "$REL_DIR/desktop"
  install -m 644 ./desktop/ServerPanel.exe "$REL_DIR/desktop/ServerPanel.exe"
  install -m 644 ./desktop/update.json "$REL_DIR/desktop/update.json"
  if [ -f ./desktop/update-beta.json ]; then install -m 644 ./desktop/ServerPanel-beta.exe ./desktop/update-beta.json "$REL_DIR/desktop/"; fi
  for extra in qemu-win64.zip ServerPanel-offline.zip; do if [ -f "./desktop/$extra" ]; then install -m 644 "./desktop/$extra" "$REL_DIR/desktop/$extra"; fi; done
fi
install -d -m 755 "$REL_DIR/internal/migration"
install -m 644 "$POSTGRES_SCHEMA" "$REL_DIR/internal/migration/postgres_schema.sql"
# Keep the root-owned helper target stable across atomic release switches. The
# Agent service itself runs from current/, while sudoers intentionally points
# only at this fixed, root-owned copy for software/operation helpers.
install -d -m 755 "$REL_DIR/web"
cp -r "$WEB_DIR/." "$REL_DIR/web/"
printf '%s\n' "$RELEASE" > "$REL_DIR/VERSION"
chmod 644 "$REL_DIR/VERSION"
chown -R root:root "$REL_DIR"
chmod -R go-w "$REL_DIR"

# --- secrets env (generated once, never overwritten on upgrade) -------------
if [ ! -f "$ENV_FILE" ]; then
  KEY=$(head -c 32 /dev/urandom | base64)
  umask 077
  cat > "$ENV_FILE" <<EOF
# Server Panel secrets - mode 600, root only. Never commit this file.
PANEL_DATABASE_URL=${CONFIGURED_DATABASE_URL}
PANEL_CREDENTIAL_ENCRYPTION_KEY=${KEY}
PANEL_AI_API_KEY=
EOF
  chmod 600 "$ENV_FILE"
  echo "generated $ENV_FILE"
elif ! grep -q '^PANEL_CREDENTIAL_ENCRYPTION_KEY=.' "$ENV_FILE"; then
  # deps/setup.sh --write-env creates the file with only the dependency
  # addresses; the credential key is still generated here, exactly once.
  printf 'PANEL_CREDENTIAL_ENCRYPTION_KEY=%s\n' "$(head -c 32 /dev/urandom | base64)" >> "$ENV_FILE"
  chmod 600 "$ENV_FILE"
  echo "added PANEL_CREDENTIAL_ENCRYPTION_KEY to $ENV_FILE"
fi

# Fresh installs also need the checked-in PostgreSQL schema before the Panel
# service starts; runtime intentionally refuses to bootstrap a missing schema.
PANEL_DATABASE_URL="$CONFIGURED_DATABASE_URL" "$REL_DIR/server-panel-migrate" \
  --schema "$REL_DIR/internal/migration/postgres_schema.sql"

# The Panel resolves VM data outside its immutable release tree at startup.
# Install the restricted executor first so its installer prepares that durable
# data layout before newVMLabService initializes in the Panel process.
if [ "$INSTALL_VM_EXECUTOR" = 1 ]; then
  sh "$REL_DIR/deploy/agent/install-vm-executor.sh" "$REL_DIR/server-panel-vm-executor"
fi

# Keep the stable privileged helper and release pointer behind successful
# database migration so a failed preflight never activates a partial runtime.
install -o root -g root -m 755 "$AGENT_BIN" /usr/local/bin/server-panel-agent

# --- atomic current symlink -------------------------------------------------
ln -sfn "$REL_DIR" "$BASE/current"
# The console recovery command (reset-password, reset-mfa, allow-all-addresses).
if [ -x "$REL_DIR/server-panel-admin" ]; then ln -sfn "$BASE/current/server-panel-admin" /usr/local/sbin/server-panel-admin; fi

# --- systemd ----------------------------------------------------------------
install -m 644 deploy/systemd/server-panel.service /etc/systemd/system/server-panel.service
install -m 644 deploy/systemd/linux-agent.service   /etc/systemd/system/linux-agent.service
# systemd < 232 (CentOS 7) ignores ProtectSystem=strict and ReadWritePaths=;
# the same equivalent as in upgrade.sh.
systemd_version=$(systemctl --version 2>/dev/null | awk 'NR==1 {print $2}')
case "$systemd_version" in (''|*[!0-9]*) systemd_version=999 ;; esac
if [ "$systemd_version" -lt 232 ]; then
  install -d -m 755 /etc/systemd/system/server-panel.service.d
  printf '# Managed by deploy/upgrade.sh for systemd %s.\n[Service]\nProtectSystem=full\nReadWriteDirectories=/var/lib/server-panel /var/log/server-panel /etc/server-panel\n' "$systemd_version" \
    > /etc/systemd/system/server-panel.service.d/10-legacy-systemd-hardening.conf
fi
systemctl daemon-reload
systemctl enable --now server-panel.service

ok=""
for _ in $(seq 1 60); do
  if curl -fsS "$HEALTH_URL" >/dev/null 2>&1 && curl -fsS "$READY_URL" >/dev/null 2>&1; then ok=1; break; fi
  sleep 1
done
[ -n "$ok" ] || { echo "install health/readiness check failed" >&2; exit 1; }

# What upgrade.sh also keeps in place: the panel host's own Agent, the daily
# backup, one-click rollback and upgrade, and recovery of an interrupted
# upgrade. Best effort: the panel itself is up.
install -d -o server-panel -g server-panel -m 750 "$DATA/panel-backups" "$DATA/upgrade"
install -d -o root -g root -m 755 "$BASE/libexec"
for helper in rollback panel-rollback panel-upgrade; do
  install -o root -g root -m 755 "deploy/$helper.sh" "$BASE/libexec/$helper.sh"
done
install -o root -g root -m 755 deploy/upgrade-recover.sh /usr/local/sbin/server-panel-upgrade-recover
for unit in deploy/systemd/server-panel-local-agent.* deploy/systemd/server-panel-backup.* deploy/systemd/server-panel-rollback.* deploy/systemd/server-panel-upgrade.* deploy/systemd/server-panel-upgrade-recover.service; do
  install -m 644 "$unit" "/etc/systemd/system/${unit##*/}"
done
systemctl daemon-reload
systemctl enable server-panel-upgrade-recover.service >/dev/null 2>&1 || echo "warning: could not enable upgrade recovery at boot" >&2
systemctl enable --now server-panel-local-agent.path server-panel-backup.timer server-panel-backup.path server-panel-rollback.path server-panel-upgrade.path >/dev/null 2>&1 \
  || echo "warning: could not enable the panel's timers and triggers" >&2

echo "== install complete =="
# HTTPS is on by default. Show the address and the certificate fingerprint,
# so the first browser warning about the self-signed certificate can be
# checked against it.
HTTPS_PORT=$(sed -n 's/^PANEL_HTTPS_PORT=//p' "$ENV_FILE" 2>/dev/null | tail -n1)
HTTPS_PORT=${HTTPS_PORT:-8443}
if ! grep -q '^PANEL_HTTPS=off' "$ENV_FILE" 2>/dev/null && command -v openssl >/dev/null 2>&1; then
  FINGERPRINT=$(openssl s_client -connect "127.0.0.1:$HTTPS_PORT" </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256 2>/dev/null | sed 's/^[^=]*=//')
  if [ -n "$FINGERPRINT" ]; then
    echo "open:   https://<this server's address>:$HTTPS_PORT"
    echo "        certificate SHA-256 fingerprint (check it on the browser's warning page):"
    echo "        $FINGERPRINT"
  fi
fi
# The first administrator: a one-time password, shown only here, changed at
# the first sign-in. A reused database that already has one is left alone.
# PANEL_SKIP_ADMIN=1: the caller (the one-click installer) creates it.
if [ "${PANEL_SKIP_ADMIN:-0}" != 1 ] && [ -x "$REL_DIR/server-panel-admin" ]; then
  FIRST_PASSWORD=$("$REL_DIR/server-panel-admin" create-first-admin admin 2>/dev/null || true)
  if [ -n "$FIRST_PASSWORD" ]; then
    echo "sign in: user admin, one-time password $FIRST_PASSWORD"
    echo "         (valid for 24 hours, changed at the first sign-in; after that: server-panel-admin reset-password admin)"
    echo "首次登录：用户名 admin，一次性密码见上一行，24 小时内有效，登录后立即修改。"
  fi
  unset FIRST_PASSWORD
fi
echo "panel:  systemctl status server-panel"
echo "logs:   journalctl -u server-panel -f  (or $LOG)"
