# Upgrade & Rollback (v4.0.0)

Upgrades are release-based and preserve the database, `/etc/server-panel.env`,
and Agent identities. A failed upgrade rolls back automatically.

## Layout

```
/opt/server-panel/
├── current -> releases/v4.0.0     # atomic symlink
├── releases/                      # one dir per release
├── backup/                        # per-upgrade snapshots
└── config/
```

## Upgrade

```sh
sudo RELEASE=v4.0.0 ./deploy/upgrade.sh
```

Steps performed:
1. Snapshot the previous release pointer and a copy of `v4-panel.db` into
   `/opt/server-panel/backup/<stamp>/`.
2. Stage the new release under `releases/<RELEASE>`.
3. Stop the panel, repoint `current`, start the panel.
4. Poll `/health`; on failure, restore the previous `current` symlink and the
   DB copy, then restart — leaving the system on the prior release.

The database, env file, and Agent config/identity are never modified.

## Rollback (manual)

```sh
sudo ./deploy/rollback.sh            # latest backup
sudo BACKUP=<stamp> ./deploy/rollback.sh   # specific backup
sudo RESTORE_DB=1 ./deploy/rollback.sh     # also restore the DB copy
```

## Agent upgrades

Agents are upgraded by replacing the binary and restarting the service; the
config (and therefore the Agent identity) is preserved. Linux:
`deploy/agent/install-linux.sh` uses the owned V8 config without re-enrollment
and restarts the dedicated V8 Agent and structured software helper. It does
not overwrite legacy Agent services or weaken `NoNewPrivileges`. Existing
sidecars require the explicit `IMPORT_CONFIG`/`REPLACE_SERVICE` migration
described in the installation guide. Windows: re-run the install PS1.

## Uninstall

```sh
sudo ./deploy/uninstall.sh          # keep data
sudo PURGE=1 ./deploy/uninstall.sh  # remove data + secrets
```
