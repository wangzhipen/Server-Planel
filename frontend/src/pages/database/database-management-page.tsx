// Databases on a host: engines, databases, users and backups.
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import "@/i18n/pages/database-delete";
import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, Database, KeyRound, Loader2, Plus, RefreshCw, Trash2, Upload } from "lucide-react";
import { v8Api } from "@/api/v8";
import { hasCapabilityMatrix } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useDefaultHost } from "@/lib/use-default-host";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { DatabaseOps } from "@/pages/database-ops";
import { RedisManager } from "@/pages/redis-manager";
import { MongoManager } from "@/pages/mongo-manager";
import { DatabaseDataBrowser } from "@/pages/database-data-browser";
import { DatabaseSQL } from "@/pages/database-sql";
import { DatabaseReplication } from "@/pages/database/replication";
import { DatabasePITR } from "@/pages/database/pitr";
import { GrantsEditor, PgGrantsEditor, PG_LEVELS, PRESETS } from "@/pages/database-grants";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DataTable } from "@/components/data-table";
import { DetailDrawer, DetailFields } from "@/components/detail-drawer";
import { ensureDatabaseBackup, removeDatabaseBackups } from "@/pages/backup-defaults";
import { DatabaseCreateWizard, type DatabaseDraft } from "@/pages/database-create-wizard";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/usability-fixes";
import { Select } from "@/components/ui/select";
import { DatabaseImportDialog } from "@/pages/database-tools";
import { credentialKey, databaseErrorMessage, type Engine, EngineCard, engineDefaults, inputClass, parseDatabaseEngines, type Pending, readSaved, requireSuccess, rows, systemDatabases } from "@/pages/database/parts";
import "@/i18n/pages/database-management-page";

export function DatabaseManagementPage({
  onBack,
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; onBack?: () => void } = {}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }).then((response) => requireSuccess(response, t("core.operationFailed"))), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostId = preferredHostId || selectedHostId;
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useV8Query(
    (signal) => hostId ? v8Api.getHostCapabilities(hostId, { signal }).then((response) => requireSuccess(response, t("core.operationFailed"))) : Promise.resolve(undefined),
    [hostId, t],
    { enabled: Boolean(hostId && hosts.data && host), passSignal: true, dedupKey: hostId ? `host-capabilities:${hostId}` : undefined, cacheTtlMs: 5000 },
  );
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const rowsSupported = mode !== "agent" || Boolean((capabilities.data?.agent as { capabilities?: string[] } | undefined)?.capabilities?.includes("database.rows"));
  const readyByCapability = Boolean(hostId && capabilities.data && !capabilities.error && hasCapabilityMatrix(capabilities.data.capabilityMatrix, "databases"));
  const ready = requestedReady ?? readyByCapability;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: hostId,
    selectedHostExists: Boolean(host),
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities.data?.agent.status,
    capabilityReady: readyByCapability,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const message = requestedMessage || (capabilities.loading ? t("core.loading") : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "database", connectionMode: mode }) || (capabilities.error ? errorMessage(capabilities.error, t) : ""));

  const fallbackHost = useDefaultHost(hosts.data?.hosts);

  useEffect(() => {
    if (!preferredHostId && !selectedHostId && fallbackHost) setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);

  const status = useV8Query(
    (signal) => hostId && ready ? v8Api.runHostOperation(hostId, "database", { area: "database", action: "status" }, { signal }).then((response) => requireSuccess(response, t("core.operationFailed"))) : Promise.resolve(undefined),
    [hostId, ready, t],
    { enabled: Boolean(hostId && ready), passSignal: true, dedupKey: hostId ? `database-status-${hostId}` : undefined },
  );
  const engines = useMemo(() => {
    const result = status.data?.result as Record<string, unknown> | undefined;
    return status.data ? parseDatabaseEngines(String(result?.output || "")) : undefined;
  }, [status.data]);

  const [engine, setEngine] = useState<Engine>("mysql");
  const [mongoAnyway, setMongoAnyway] = useState(false);
  const [saved, setSaved] = useState(() => (hostId ? readSaved(hostId) : undefined));
  useEffect(() => { setSaved(hostId ? readSaved(hostId, engine) : undefined); setSwitchingAccount(false); setLogin({ username: engineDefaults[engine].username, password: "", port: engineDefaults[engine].port }); setTab("databases"); }, [hostId, engine]);
  // The admin credential is stored on the panel server; the browser only
  // remembers which one it used. A new browser (or cleared site data) picks
  // up the server-side credential instead of asking for the password again.
  const [switchingAccount, setSwitchingAccount] = useState(false);
  const serverCredentialId = hostId ? `db-${engine}-${hostId}`.replace(/[^A-Za-z0-9_.-]/g, "-").slice(0, 120) : "";
  const connectionSettings = useV8Query(
    (signal) => v8Api.call<{ success: boolean; connection?: { credentialId: string; port: number; username: string } | null }>("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/database/connection?engine=${engine}`, undefined, { signal }),
    [hostId, engine], { enabled: Boolean(hostId), passSignal: true, dedupKey: `database-connection:${hostId}:${engine}` },
  );
  useEffect(() => {
    if (!switchingAccount && connectionSettings.data?.connection) setSaved(connectionSettings.data.connection);
  }, [connectionSettings.data, hostId, engine]);
  const storedCredentials = useV8Query(
    (signal) => (hostId && !saved ? v8Api.listCredentials({ signal }) : Promise.resolve(undefined)),
    [hostId, Boolean(saved)],
    { enabled: Boolean(hostId && !saved), passSignal: true, dedupKey: "credentials-list" },
  );
  useEffect(() => {
    if (saved || switchingAccount || !hostId || !connectionSettings.data?.success || connectionSettings.data.connection) return;
    const items = ((storedCredentials.data as { credentials?: Array<{ id?: string; displayName?: string }> } | undefined)?.credentials) || [];
    const match = items.find((item) => item.id === serverCredentialId);
    if (match) setSaved({ credentialId: serverCredentialId, port: Number(engineDefaults[engine].port), username: match.displayName || "" });
  }, [saved, switchingAccount, hostId, storedCredentials.data, serverCredentialId, engine, connectionSettings.data]);
  const [login, setLogin] = useState({ username: "root", password: "", port: "3306" });
  const [connecting, setConnecting] = useState(false);
  const connectionAttempt = useRef<AbortController>();
  useEffect(() => {
    setConnecting(false);
    return () => { connectionAttempt.current?.abort(); };
  }, [hostId, engine]);
  const [tab, setTab] = useState<"databases" | "users" | "ops" | "sql" | "replication" | "pitr">("databases");
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const [importing, setImporting] = useState("");
  const [creatingDatabase, setCreatingDatabase] = useState(false);
  const [userDraft, setUserDraft] = useState({ name: "", password: "", database: "", permission: "ALL PRIVILEGES" });
  const [grantDraft, setGrantDraft] = useState({ database: "", permission: "ALL PRIVILEGES" });
  const [pending, setPending] = useState<Pending | null>(null);
  const [newPassword, setNewPassword] = useState("");
  const [acting, setActing] = useState(false);
  const [backupBeforeDrop, setBackupBeforeDrop] = useState(true);

  const credentialId = saved?.credentialId || "";
  const port = saved?.port || Number(engineDefaults[engine].port);
  const query = `?engine=${engine}&credentialId=${encodeURIComponent(credentialId)}&port=${port}`;
  const configured = Boolean(hostId && ready && credentialId);
  const databases = useV8Query(
    (signal) => configured ? v8Api.listDatabaseDatabases(hostId, { query, signal }).then((response) => requireSuccess(response, t("core.operationFailed"))) : Promise.resolve(undefined),
    [hostId, configured, query, t],
    { enabled: configured, passSignal: true, dedupKey: hostId ? `databases-${hostId}-${engine}-${credentialId}-${port}` : undefined },
  );
  const connected = configured && !databases.error && Boolean(databases.data?.success);
  const [dataDatabase, setDataDatabase] = useState("");
  const [detailDatabase, setDetailDatabase] = useState("");
  useEffect(() => { setDataDatabase(""); setDetailDatabase(""); }, [hostId, engine]);
  const users = useV8Query(
    (signal) => connected ? v8Api.listDatabaseUsers(hostId, { query, signal }).then((response) => requireSuccess(response, t("core.operationFailed"))) : Promise.resolve(undefined),
    [hostId, connected, query, t],
    { enabled: connected, passSignal: true, dedupKey: hostId ? `database-users-${hostId}-${engine}-${credentialId}-${port}` : undefined },
  );
  const grantsUser = pending?.kind === "grants" ? pending.name : "";
  const permissions = useV8Query(
    (signal) => connected && grantsUser ? v8Api.listDatabasePermissions(hostId, grantsUser, { query, signal }).then((response) => requireSuccess(response, t("core.operationFailed"))) : Promise.resolve(undefined),
    [hostId, connected, grantsUser, query, t],
    { enabled: Boolean(connected && grantsUser), passSignal: true, dedupKey: grantsUser ? `database-permissions-${hostId}-${grantsUser}` : undefined },
  );
  // Per-database table count, rows and size (MySQL), from the tables view.
  const schemaTables = useV8Query(
    (signal) => v8Api.getDatabaseOps(hostId, "tables", { query, signal }),
    [hostId, connected, engine, query],
    { enabled: connected && engine === "mysql" && tab === "databases", passSignal: true, dedupKey: `db-schema-stats-${hostId}-${query}` },
  );
  const schemaLoading = schemaTables.loading;
  const schemaStats = useMemo(() => {
    const stats = new Map<string, { tables: number; rows: number; bytes: number; collation: string }>();
    const data = (schemaTables.data as { response?: { rows?: string[][] } } | undefined)?.response?.rows || [];
    for (const row of data) {
      const [schema, , , rowCount, dataBytes, indexBytes, , collation] = row;
      const item = stats.get(schema) || { tables: 0, rows: 0, bytes: 0, collation: "" };
      item.tables += 1;
      item.rows += Number(rowCount) || 0;
      item.bytes += (Number(dataBytes) || 0) + (Number(indexBytes) || 0);
      item.collation ||= collation || "";
      stats.set(schema, item);
    }
    return stats;
  }, [schemaTables.data]);
  const databaseRows = rows(databases.data?.response, "databases").map((item) => String(item.name || "")).filter(Boolean);
  const userRows = rows(users.data?.response, "users").map((item) => ({ name: String(item.name || item.user || ""), host: String(item.host || "%") })).filter((item) => item.name);
  const userDatabases = databaseRows.filter((name) => !systemDatabases.has(name));

  async function connect() {
    const portValue = Number(login.port);
    if (!login.username.trim() || !login.password || !Number.isInteger(portValue) || portValue < 1 || portValue > 65535) {
      toast(t("databaseManagementPage.fillInTheForm"), t("databaseManagementPage.usernamePasswordAndA"));
      return;
    }
    connectionAttempt.current?.abort();
    const controller = new AbortController();
    connectionAttempt.current = controller;
    const current = () => connectionAttempt.current === controller && !controller.signal.aborted;
    setConnecting(true);
    try {
      // Validate request-scoped credentials before touching the stable ID
      // referenced by database operations and backup policies.
      requireSuccess(await v8Api.call<{ success: boolean }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/database/test`, {
        engine, port: portValue, username: login.username.trim(), password: login.password,
      }, { signal: controller.signal }), t("core.operationFailed"));
      if (!current()) return;
      const id = `db-${engine}-${hostId}`.replace(/[^A-Za-z0-9_.-]/g, "-").slice(0, 120);
      const payload = { id, username: login.username.trim(), password: login.password };
      let stored;
      try {
        stored = await v8Api.updateCredential(id, payload, { signal: controller.signal });
      } catch (error) {
        const status = (error as { status?: number }).status;
        // Members create their own server-assigned credential; administrators
        // create only when the stable ID is missing. Never retry a failed save
        // as a second write after a timeout or server error.
        if (!current() || status !== 404 && status !== 403) throw error;
        stored = await v8Api.createCredential(payload, { signal: controller.signal });
      }
      requireSuccess(stored, t("core.operationFailed"));
      if (!current()) return;
      const savedId = String(stored?.credential?.id || id);
      const next = { credentialId: savedId, port: portValue, username: login.username.trim() };
      requireSuccess(await v8Api.call<{success: boolean}>("PUT", `/api/v8/hosts/${encodeURIComponent(hostId)}/database/connection`, {engine, port: portValue, credentialId: savedId}, {signal: controller.signal}), t("core.operationFailed"));
      if (!current()) return;
      try { window.localStorage.setItem(credentialKey(hostId, engine), JSON.stringify(next)); } catch { /* preference only */ }
      setSaved(next);
      setLogin((value) => ({ ...value, password: "" }));
      toast(t("databaseManagementPage.connectedTo", { engine: engineDefaults[engine].label }), `${next.username}@127.0.0.1:${next.port}`);
    } catch (error) {
      if (current()) toast(t("databaseManagementPage.connectionFailed"), databaseErrorMessage(error, t, tx));
    } finally {
      if (current()) setConnecting(false);
    }
  }

  function disconnect() {
    try { window.localStorage.removeItem(credentialKey(hostId, engine)); } catch { /* preference only */ }
    setSwitchingAccount(true);
    setSaved(undefined);
  }

  /** Runs one action, says it is done and reloads; throws a readable error when it fails. */
  async function act(action: () => Promise<{ success: boolean }>, done: string) {
    setActing(true);
    try {
      requireSuccess(await action(), t("core.operationFailed"));
      toast(done);
      databases.reload();
      users.reload();
    } catch (error) {
      throw new Error(databaseErrorMessage(error, t, tx));
    } finally {
      setActing(false);
    }
  }
  async function run(action: () => Promise<{ success: boolean }>, done: string) {
    try {
      await act(action, done);
      return true;
    } catch (error) {
      toast(t("databaseManagementPage.actionFailed"), errorMessage(error, t));
      return false;
    }
  }

  const base = { engine, port, credentialId, confirm: true };
  /** The wizard's last step. Once the database exists, a user or backup that
   * cannot be set up is reported, never a reason to call the creation failed. */
  async function createDatabaseFrom(draft: DatabaseDraft) {
    const name = draft.name;
    await act(() => v8Api.createDatabase(hostId, { ...base, database: name }), t("databaseManagementPage.databaseCreated"));
    setCreatingDatabase(false);
    if (draft.user.name) {
      const user = draft.user.name;
      if (await run(() => v8Api.createDatabaseUser(hostId, { ...base, database: "", user, password: draft.user.password }), t("databaseManagementPage.userCreated")))
        await run(() => v8Api.updateDatabaseUserPermissions(hostId, user, { ...base, database: name, user, permission: draft.user.permission, action: "grant" }), t("databaseManagementPage.canUse", { user, name }));
    }
    if (!draft.backup) return;
    try {
      if (await ensureDatabaseBackup({ hostId, engine, port, credentialId, database: name }, tx) === "created") toast(t("databaseManagementPage.dailyBackupOn"), t("databaseManagementPage.isBackedUpDaily", { name }));
    } catch (error) {
      toast(t("databaseManagementPage.databaseCreatedButThe"), databaseErrorMessage(error, t, tx));
    }
  }
  async function createUser() {
    const name = userDraft.name.trim();
    if (!/^[A-Za-z0-9_.-]{1,32}$/.test(name) || userDraft.password.length < 6) { toast(t("databaseManagementPage.checkTheForm"), t("databaseManagementPage.lettersDigitsForThe")); return; }
    const ok = await run(() => v8Api.createDatabaseUser(hostId, { ...base, database: "", user: name, password: userDraft.password }), t("databaseManagementPage.userCreated"));
    if (ok && userDraft.database) await run(() => v8Api.updateDatabaseUserPermissions(hostId, name, { ...base, database: userDraft.database, user: name, permission: userDraft.permission, action: "grant" }), t("databaseManagementPage.granted"));
    if (ok) { setUserDraft({ name: "", password: "", database: "", permission: "ALL PRIVILEGES" }); setPending(null); }
  }
  async function confirmPending() {
    if (!pending) return;
    if (pending.kind === "dropDatabase") {
      const name = pending.name;
      if (backupBeforeDrop && !(await run(() => v8Api.createDatabaseBackup(hostId, { ...base, database: name }), t("databaseManagementPage.backedUp", { name })))) return;
      if (!(await run(() => v8Api.deleteDatabase(hostId, name, { confirm: true }, { query }), t("databaseManagementPage.databaseDeleted")))) return;
      setPending(null);
      try {
        const removed = await removeDatabaseBackups(hostId, engine, name);
        if (removed) toast(t("databaseDelete.removed", { n: removed }));
      } catch (error) {
        toast(t("databaseDelete.notRemoved", { error: errorMessage(error, t) }));
      }
    }
    else if (pending.kind === "dropUser") { if (await run(() => v8Api.deleteDatabaseUser(hostId, pending.name, { confirm: true }, { query }), t("databaseManagementPage.userDeleted"))) setPending(null); }
    else if (pending.kind === "password") {
      if (newPassword.length < 6) { toast(t("databaseManagementPage.useAtLeast6")); return; }
      if (await run(() => v8Api.updateDatabaseUserPassword(hostId, pending.name, { password: newPassword, confirm: true, engine, port, credentialId }), t("databaseManagementPage.passwordChanged"))) { setNewPassword(""); setPending(null); }
    }
  }
  async function changeGrant(action: "grant" | "revoke") {
    if (pending?.kind !== "grants" || !grantDraft.database) return;
    if (await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database: grantDraft.database, user: pending.name, permission: grantDraft.permission, action }), action === "grant" ? t("databaseManagementPage.granted") : t("databaseManagementPage.revoked"))) permissions.reload();
  }

  const current = engines?.[engine];
  const postgresAvailable = engines?.postgresql && engines.postgresql.state !== "missing";
  if (connected && dataDatabase) return <DatabaseDataBrowser key={`${hostId}:${engine}:${port}:${credentialId}:${dataDatabase}`} hostId={hostId} database={dataDatabase} credentialId={credentialId} port={port} engine={engine} onClose={() => setDataDatabase("")} />;
  const label = { system: t("databaseManagementPage.system"), browse: t("databaseManagementPage.browse"), drop: t("databaseManagementPage.delete"), tables: t("databaseManagementPage.tables"), rows: t("databaseManagementPage.rows"), size: t("databaseManagementPage.size"), collation: t("databaseManagementPage.collation") };
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-0">
          <p className="text-2xl font-semibold tracking-tight">{t("nav.database.label")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t("databaseManagementPage.databaseServiceStatusAnd")}</p>
        </div>
        <PageBarActions className="ml-auto flex flex-wrap gap-2">
          {onBack && <Button variant="outline" size="sm" className="max-md:hidden" onClick={onBack}><ArrowLeft className="h-4 w-4" />{t("databaseManagementPage.back")}</Button>}
          {!preferredHostId && (
            <Select aria-label={t("common.selectHost")} value={hostId} onChange={(event) => setSelectedHostId(event.target.value)} className="w-auto h-9 rounded-lg border bg-background px-3 text-sm">
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}
            </Select>
          )}
          <Button variant="outline" size="sm" onClick={() => { status.reload(); databases.reload(); users.reload(); }}><RefreshCw className={`h-4 w-4 ${status.loading ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>
        </PageBarActions>
      </div>
      {!ready && <HostAvailabilityNotice state={availabilityState} message={message} />}

      <section className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(220px,1fr))]">
        <EngineCard name="MySQL / MariaDB" engine={connected && engine === "mysql" ? { state: "running", version: engines?.mysql.version || "" } : engines?.mysql} loading={status.loading} />
        <EngineCard name="PostgreSQL" engine={connected && engine === "postgresql" ? { state: "running", version: engines?.postgresql.version || "" } : engines?.postgresql} loading={status.loading} />
        <EngineCard name="Redis" engine={engines?.redis} loading={status.loading} />
        <EngineCard name="MongoDB" engine={engines?.mongodb} loading={status.loading} />
      </section>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center gap-3">
            <div className="min-w-0">
              <CardTitle className="flex flex-wrap items-center gap-2"><KeyRound className="h-4 w-4 text-primary" />
                {postgresAvailable || engine === "postgresql" ? (
                  <TabBar>
                    {(["mysql", "postgresql"] as const).map((value) => <TabBarItem key={value} active={engine === value} onClick={() => setEngine(value)}>{engineDefaults[value].label}</TabBarItem>)}
                  </TabBar>
                ) : engineDefaults[engine].label}
              </CardTitle>
              <CardDescription>
                {connected ? t("databaseManagementPage.connectedAs1270", { user: saved?.username || "—", port }) : configured && databases.loading ? t("databaseManagementPage.verifyingTheSavedDatabase") : t("databaseManagementPage.signInWithA")}
              </CardDescription>
            </div>
            {connected && <Button variant="ghost" size="sm" className="ml-auto" onClick={disconnect}>{t("databaseManagementPage.switchAccount")}</Button>}
          </div>
        </CardHeader>
        <CardContent>
          {!saved && connectionSettings.error && <p role="alert" className="mb-3 text-sm text-destructive">{databaseErrorMessage(connectionSettings.error, t, tx)}</p>}
          {configured && databases.error && <p role="alert" className="mb-3 text-sm text-destructive">{databaseErrorMessage(databases.error, t, tx)}</p>}
          {!connected ? (
            current?.state === "missing" ? (
              <p className="rounded-xl bg-muted/50 p-4 text-sm text-muted-foreground">{t("databaseManagementPage.noFoundOnThis", { engine: engineDefaults[engine].label })}</p>
            ) : (
              <div className="grid gap-5 rounded-2xl border bg-muted/20 p-4 sm:p-5 md:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)]">
                <div className="space-y-3">
                  <span className="grid h-11 w-11 place-items-center rounded-xl bg-primary/10 text-primary"><KeyRound className="h-5 w-5" /></span>
                  <p className="text-base font-semibold">{t("databaseManagementPage.connectTo", { engine: engineDefaults[engine].label })}</p>
                  <ul className="space-y-1.5 text-xs leading-relaxed text-muted-foreground">
                    <li>· {t("databaseManagementPage.thePanelConnectsTo")}</li>
                    <li>· {t("databaseManagementPage.thePasswordIsStored")}</li>
                    <li>· {t("databaseManagementPage.onceConnectedBrowseEvery")}</li>
                  </ul>
                </div>
                <form className="grid content-start gap-3 sm:grid-cols-[minmax(0,1fr)_7rem]" onSubmit={(event) => { event.preventDefault(); void connect(); }}>
                  <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseManagementPage.adminUser")}</span><Input className={inputClass} value={login.username} autoComplete="username" onChange={(event) => setLogin({ ...login, username: event.target.value })} /></label>
                  <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseManagementPage.port")}</span><Input className={inputClass} inputMode="numeric" value={login.port} onChange={(event) => setLogin({ ...login, port: event.target.value })} /></label>
                  <label className="space-y-1.5 text-sm sm:col-span-2"><span className="text-muted-foreground">{t("databaseManagementPage.password")}</span><Input className={inputClass} type="password" autoComplete="current-password" value={login.password} onChange={(event) => setLogin({ ...login, password: event.target.value })} placeholder={engine === "mysql" ? t("databaseManagementPage.theRootPasswordSet") : t("databaseManagementPage.passwordOfThePostgres")} /></label>
                  <Button type="submit" className="h-10 sm:col-span-2" disabled={!ready || connecting}>{connecting && <Loader2 className="h-4 w-4 animate-spin" />}{connecting ? t("databaseManagementPage.checking") : t("databaseManagementPage.connect")}</Button>
                </form>
              </div>
            )
          ) : (
            <div className="space-y-4">
              <TabBar>
                {(["databases", "users", ...(engine === "mysql" ? ["ops"] : []), ...(isAdmin ? ["sql", "replication", "pitr"] : [])] as Array<typeof tab>).map((value) => (
                  <TabBarItem key={value} active={tab === value} onClick={() => setTab(value)}>
                    {value === "databases" ? t("databaseManagementPage.databases", { n: userDatabases.length }) : value === "users" ? t("databaseManagementPage.users", { n: userRows.length }) : value === "sql" ? t("databaseManagementPage.sql") : value === "replication" ? t("dbreplica.tab") : value === "pitr" ? t("dbPitr.tab") : t("databaseManagementPage.operations")}
                  </TabBarItem>
                ))}
              </TabBar>
              {tab === "pitr" && isAdmin ? <DatabasePITR hostId={hostId} hostName={host?.name || hostId} engine={engine} databases={userDatabases} /> : tab === "replication" && isAdmin ? <DatabaseReplication hostId={hostId} hostName={host?.name || hostId} engine={engine} /> : tab === "sql" && isAdmin ? <DatabaseSQL hostId={hostId} engine={engine} port={port} credentialId={credentialId} databases={userDatabases} /> : tab === "ops" && engine === "mysql" ? <DatabaseOps hostId={hostId} query={query} base={{ engine: "mysql", port, credentialId }} /> : tab === "databases" ? (
                <>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button disabled={acting} onClick={() => setCreatingDatabase(true)}><Plus className="h-4 w-4" />{t("databaseManagementPage.newDatabase")}</Button>
                  </div>
                  <DataTable
                    id={`databases-${engine}`}
                    rows={[...databaseRows].sort((left, right) => Number(systemDatabases.has(left)) - Number(systemDatabases.has(right)) || left.localeCompare(right))}
                    rowKey={(name) => name}
                    loading={databases.loading && !databaseRows.length}
                    error={databases.error ? databaseErrorMessage(databases.error, t, tx) : undefined}
                    onRetry={databases.reload}
                    rowClassName={(name) => systemDatabases.has(name) ? "text-muted-foreground" : undefined}
                    onRowClick={setDetailDatabase}
                    activeKey={detailDatabase}
                    exportName="databases"
                    columns={[
                      { key: "name", header: t("databaseManagementPage.database"), required: true, width: 240, value: (name) => name, cell: (name) => { const system = systemDatabases.has(name); const browsable = engine === "mysql" && !system && rowsSupported; return <div className="flex items-center gap-2">
                                  <Database className={`h-4 w-4 shrink-0 ${system ? "text-muted-foreground/60" : "text-primary"}`} />
                                  {browsable ? <PlainButton type="button" className="truncate text-left font-mono text-body-sm font-medium text-primary hover:underline" onClick={() => setDataDatabase(name)}>{name}</PlainButton> : <span className="truncate font-mono text-body-sm font-medium">{name}</span>}
                                  {system && <span className="shrink-0 rounded bg-muted px-1.5 text-micro">{label.system}</span>}
                                </div>; } },
                      ...(engine === "mysql" ? [
                        { key: "tables", header: label.tables, width: 90, align: "right" as const, value: (name: string) => schemaStats.get(name)?.tables, cell: (name: string) => { const stats = schemaStats.get(name); return <span className="tabular-nums">{systemDatabases.has(name) ? "—" : stats ? stats.tables : schemaLoading ? "…" : 0}</span>; } },
                        { key: "rows", header: label.rows, width: 110, align: "right" as const, value: (name: string) => schemaStats.get(name)?.rows, cell: (name: string) => { const stats = schemaStats.get(name); return <span className="tabular-nums">{systemDatabases.has(name) ? "—" : stats ? stats.rows.toLocaleString() : schemaLoading ? "…" : 0}</span>; } },
                        { key: "size", header: label.size, width: 110, align: "right" as const, value: (name: string) => schemaStats.get(name)?.bytes, cell: (name: string) => { const stats = schemaStats.get(name); return <span className="tabular-nums">{systemDatabases.has(name) ? "—" : stats ? formatBytes(stats.bytes) : schemaLoading ? "…" : "0 B"}</span>; } },
                        { key: "collation", header: label.collation, width: 170, value: (name: string) => schemaStats.get(name)?.collation || "", cell: (name: string) => <span className="font-mono text-xs text-muted-foreground">{schemaStats.get(name)?.collation || "—"}</span> },
                      ] : []),
                      { key: "actions", header: t("databaseManagementPage.actions"), required: true, align: "right", width: 280, cell: (name) => { const system = systemDatabases.has(name); const browsable = engine === "mysql" && !system && rowsSupported; return <div className="flex justify-end gap-1">
                                  {browsable && <Button size="sm" variant="ghost" onClick={() => setDataDatabase(name)}>{label.browse}</Button>}
                                  {!system && <Button size="sm" variant="ghost" onClick={() => setTab("sql")}>SQL</Button>}
                                  {!system && isAdmin && <Button size="sm" variant="ghost" onClick={() => setImporting(name)}><Upload className="h-3.5 w-3.5" />{t("dbTools.importMenu")}</Button>}
                                  {engine === "mysql" && !system && !rowsSupported && <span className="self-center text-xs text-muted-foreground" title={t("databaseManagementPage.upgradeThisHostS")}>{t("databaseManagementPage.upgradeAgent")}</span>}
                                  {!system && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => { setBackupBeforeDrop(true); setPending({ kind: "dropDatabase", name }); }}><Trash2 className="h-3.5 w-3.5" />{label.drop}</Button>}
                                </div>; } },
                    ]}
                  />
                  {importing && <DatabaseImportDialog target={{ hostId, engine, port, credentialId, database: importing }} onClose={() => { setImporting(""); void databases.reload(); }} />}
                  {detailDatabase && (() => {
                    const name = detailDatabase;
                    const system = systemDatabases.has(name);
                    const stats = schemaStats.get(name);
                    const leave = (next: () => void) => { setDetailDatabase(""); next(); };
                    return (
                      <DetailDrawer
                        open
                        onClose={() => setDetailDatabase("")}
                        size="md"
                        title={name}
                        context={{ type: "database", id: name, name }}
                        subtitle={`${engineDefaults[engine].label} · ${host?.name || hostId}`}
                        status={system ? <span className="rounded bg-muted px-1.5 text-micro font-normal">{label.system}</span> : undefined}
                        actions={system ? undefined : <>
                          {engine === "mysql" && rowsSupported && <Button size="sm" onClick={() => leave(() => setDataDatabase(name))}>{label.browse}</Button>}
                          {isAdmin && <Button size="sm" variant="outline" onClick={() => leave(() => setTab("sql"))}>{"SQL"}</Button>}
                          {isAdmin && <Button size="sm" variant="outline" onClick={() => leave(() => setTab("pitr"))}>{t("dbPitr.tab")}</Button>}
                          <Button size="sm" variant="outline" className="text-destructive" onClick={() => leave(() => { setBackupBeforeDrop(true); setPending({ kind: "dropDatabase", name }); })}><Trash2 className="h-3.5 w-3.5" />{label.drop}</Button>
                        </>}
                      >
                        {engine === "mysql" && !system && <DetailFields items={[
                          [label.tables, stats ? stats.tables : schemaLoading ? "…" : 0],
                          [label.rows, stats ? stats.rows.toLocaleString() : schemaLoading ? "…" : 0],
                          [label.size, stats ? formatBytes(stats.bytes) : schemaLoading ? "…" : "0 B"],
                          [label.collation, <span key="collation" className="font-mono text-xs">{stats?.collation || "—"}</span>],
                        ]} />}
                      </DetailDrawer>
                    );
                  })()}
                </>
              ) : (
                <>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button onClick={() => setPending({ kind: "createUser" })} disabled={acting}><Plus className="h-4 w-4" />{t("databaseManagementPage.createUser")}</Button>
                  </div>
                  <DataTable
                    id={`database-users-${engine}`}
                    rows={userRows}
                    rowKey={(item) => `${item.name}@${item.host}`}
                    loading={users.loading && !userRows.length}
                    error={users.error ? databaseErrorMessage(users.error, t, tx) : undefined}
                    onRetry={users.reload}
                    columns={[
                      { key: "name", header: t("databaseManagementPage.user"), required: true, width: 240, value: (item) => item.name, cell: (item) => <span className="font-mono text-body-sm font-medium">{item.name}</span> },
                      { key: "host", header: engine === "postgresql" ? t("databaseManagementPage.kind") : t("databaseManagementPage.host"), width: 180, value: (item) => item.host, cell: (item) => <span className="font-mono text-xs text-muted-foreground">{engine === "postgresql" ? (item.host === "superuser" ? t("databaseManagementPage.superuser") : t("databaseManagementPage.loginRole")) : item.host}</span> },
                      { key: "actions", header: t("databaseManagementPage.actions"), required: true, align: "right", width: 240, cell: (item) => <div className="flex justify-end gap-1">
                                {(item.host === "%" || engine === "postgresql") && <Button size="sm" variant="ghost" onClick={() => { setGrantDraft({ database: userDatabases[0] || "", permission: "ALL PRIVILEGES" }); setPending({ kind: "grants", name: item.name }); }}>{t("databaseManagementPage.grants")}</Button>}
                                {(item.host === "%" || engine === "postgresql") && <Button size="sm" variant="ghost" onClick={() => { setNewPassword(""); setPending({ kind: "password", name: item.name }); }}>{t("databaseManagementPage.password2")}</Button>}
                                {(item.host === "%" || engine === "postgresql" && item.host !== "superuser") && item.name !== saved?.username && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => setPending({ kind: "dropUser", name: item.name })}>{t("databaseManagementPage.delete")}</Button>}
                              </div> },
                    ]}
                  />
                  <p className="text-xs text-muted-foreground">{engine === "postgresql" ? t("databaseManagementPage.eachDatabaseCanBe") : t("databaseManagementPage.usersCreatedHereMay")}</p>
                </>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      {hostId && ready && !/windows/i.test(String((host as { os?: string } | undefined)?.os || "")) && <RedisManager hostId={hostId} />}
      {/* Only where MongoDB runs, or on request: one in a container is not seen as a service. */}
      {hostId && ready && !/windows/i.test(String((host as { os?: string } | undefined)?.os || "")) && (engines?.mongodb.state !== "missing" || mongoAnyway ? <MongoManager hostId={hostId} /> : engines && (
        <p className="text-sm text-muted-foreground">{t("usabilityFixes.mongoMissing")} <PlainButton type="button" className="text-primary hover:underline" onClick={() => setMongoAnyway(true)}>{t("usabilityFixes.mongoConnect")}</PlainButton></p>
      ))}

      <Dialog open={creatingDatabase} onOpenChange={(open) => !open && !acting && setCreatingDatabase(false)}>
        <DialogContent className="max-w-xl">
          <DialogHeader><DialogTitle>{t("databaseManagementPage.newDatabase")}</DialogTitle><DialogDescription>{t("databaseManagementPage.threeStepsNameA")}</DialogDescription></DialogHeader>
          {creatingDatabase && (engine === "mysql" || engine === "postgresql") && <DatabaseCreateWizard engine={engine} existing={databaseRows} onCancel={() => setCreatingDatabase(false)} onCreate={createDatabaseFrom} />}
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && !acting && setPending(null)}>
        <DialogContent className={pending?.kind === "grants" && engine === "mysql" ? "max-w-2xl" : undefined}>
          {pending?.kind === "createUser" && (
            <>
              <DialogHeader><DialogTitle>{t("databaseManagementPage.createDatabaseUser")}</DialogTitle><DialogDescription>{t("databaseManagementPage.optionallyGrantAccessTo")}</DialogDescription></DialogHeader>
              <div className="space-y-3">
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseManagementPage.username")}</span><Input className={inputClass} value={userDraft.name} onChange={(event) => setUserDraft({ ...userDraft, name: event.target.value })} /></label>
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseManagementPage.password")}</span><Input className={inputClass} type="password" autoComplete="new-password" value={userDraft.password} onChange={(event) => setUserDraft({ ...userDraft, password: event.target.value })} /></label>
                <div className="grid grid-cols-2 gap-3">
                  <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseManagementPage.database2")}</span><Select className={inputClass} value={userDraft.database} onChange={(event) => setUserDraft({ ...userDraft, database: event.target.value })}><option value="">{t("databaseManagementPage.none")}</option>{userDatabases.map((name) => <option key={name}>{name}</option>)}</Select></label>
                  <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{t("databaseManagementPage.privilege")}</span><Select className={inputClass} disabled={!userDraft.database} value={userDraft.permission} onChange={(event) => setUserDraft({ ...userDraft, permission: event.target.value })}>{engine === "mysql" ? <option value="ALL PRIVILEGES">{t("databaseManagementPage.all")}</option> : PG_LEVELS.map((level) => <option key={level.id} value={level.id}>{tx(level.zh, level.en)}</option>)}{engine === "mysql" && PRESETS.filter((preset) => preset.id !== "all").map((preset) => <option key={preset.id} value={preset.keys.join(",")}>{tx(preset.zh, preset.en)}</option>)}</Select></label>
                </div>
                <div className="flex justify-end gap-2 pt-1"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button onClick={() => void createUser()} disabled={acting}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{t("databaseManagementPage.create")}</Button></div>
              </div>
            </>
          )}
          {pending?.kind === "grants" && engine === "mysql" && (
            <>
              <DialogHeader><DialogTitle>{t("databaseManagementPage.privilegesOf", { name: pending.name })}</DialogTitle><DialogDescription>{t("databaseManagementPage.tickPrivilegesPerDatabase")}</DialogDescription></DialogHeader>
              <GrantsEditor
                user={pending.name}
                lines={rows(permissions.data?.response, "permissions").map((item) => String(item.name || ""))}
                loading={permissions.loading}
                databases={userDatabases}
                busy={acting}
                onApply={async (database, grant, revoke) => {
                  if (revoke.length && !(await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database, user: pending.name, permission: revoke.join(","), action: "revoke" }), t("databaseManagementPage.revoked2", { n: revoke.length })))) return;
                  if (grant.length) await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database, user: pending.name, permission: grant.join(","), action: "grant" }), t("databaseManagementPage.granted2", { n: grant.length }));
                  permissions.reload();
                }}
              />
            </>
          )}
          {pending?.kind === "grants" && engine !== "mysql" && (
            <>
              <DialogHeader><DialogTitle>{t("databaseManagementPage.grantsFor", { name: pending.name })}</DialogTitle><DialogDescription>{t("databaseManagementPage.pickADatabaseAnd")}</DialogDescription></DialogHeader>
              <PgGrantsEditor
                lines={rows(permissions.data?.response, "permissions").map((item) => String(item.name || ""))}
                loading={permissions.loading}
                error={permissions.error ? databaseErrorMessage(permissions.error, t, tx) : undefined}
                databases={userDatabases}
                busy={acting}
                onApply={async (database, action, level) => {
                  const found = PG_LEVELS.find((item) => item.id === level);
                  const label = found ? tx(found.zh, found.en) : level;
                  if (await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database, user: pending.name, permission: level, action }), action === "grant" ? t("databaseManagementPage.setTo", { level: label }) : t("databaseManagementPage.revoked"))) permissions.reload();
                }}
              />
            </>
          )}
          {pending?.kind === "password" && (
            <>
              <DialogHeader><DialogTitle>{t("databaseManagementPage.changePasswordFor", { name: pending.name })}</DialogTitle><DialogDescription>{t("databaseManagementPage.takesEffectImmediately")}</DialogDescription></DialogHeader>
              <Input className={inputClass} type="password" autoComplete="new-password" value={newPassword} onChange={(event) => setNewPassword(event.target.value)} placeholder={t("databaseManagementPage.newPassword6Chars")} />
              <div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button onClick={() => void confirmPending()} disabled={acting}>{t("common.confirm")}</Button></div>
            </>
          )}
          {(pending?.kind === "dropDatabase" || pending?.kind === "dropUser") && (
            <>
              <DialogHeader><DialogTitle>{pending.kind === "dropDatabase" ? t("databaseManagementPage.deleteDatabase") : t("databaseManagementPage.deleteUser")}</DialogTitle><DialogDescription>{pending.kind === "dropDatabase" ? t("databaseManagementPage.permanentlyDeletesAndAll", { name: pending.name }) + " " + t("databaseDelete.policies") : t("databaseManagementPage.deletesTheDatabaseUser", { name: pending.name })}</DialogDescription></DialogHeader>
              {pending.kind === "dropDatabase" && <label className="flex items-center gap-2 text-sm"><Checkbox checked={backupBeforeDrop} onChange={(event) => setBackupBeforeDrop(event.target.checked)} />{t("databaseManagementPage.backUpBeforeDeleting")}</label>}
              <div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button variant="destructive" onClick={() => void confirmPending()} disabled={acting}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{t("databaseManagementPage.delete")}</Button></div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
