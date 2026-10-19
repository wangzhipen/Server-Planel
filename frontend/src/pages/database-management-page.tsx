import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, Database, KeyRound, Loader2, Plus, RefreshCw, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { hasCapabilityMatrix } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { DatabaseOps } from "@/pages/database-ops";
import { DatabaseDataBrowser } from "@/pages/database-data-browser";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

type Row = Record<string, unknown>;
type EngineState = { state: "running" | "stopped" | "missing" | "unknown"; version: string };
export type DatabaseEngines = { mysql: EngineState; postgresql: EngineState; redis: EngineState };

const systemDatabases = new Set(["information_schema", "mysql", "performance_schema", "sys", "postgres", "template0", "template1"]);
type Engine = "mysql" | "postgresql";
const engineDefaults: Record<Engine, { username: string; port: string; label: string }> = {
  mysql: { username: "root", port: "3306", label: "MySQL / MariaDB" },
  postgresql: { username: "postgres", port: "5432", label: "PostgreSQL" },
};
const inputClass = "h-10 w-full rounded-lg border bg-background px-3 text-sm";

function requireSuccess<T extends { success: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function rows(value: unknown, key: string): Row[] {
  const data = value && typeof value === "object" ? (value as Record<string, unknown>) : {};
  return Array.isArray(data[key]) ? (data[key] as Row[]) : [];
}

/** Parses the "database status" operation ("service <unit> <state>" and
 * "version <engine> <text>" rows). */
export function parseDatabaseEngines(output: string): DatabaseEngines {
  const units: Record<string, string> = {};
  const versions: Record<string, string> = {};
  for (const line of output.replace(/\r/g, "").split("\n")) {
    const service = /^service\s+(\S+)\s+(\S*)/.exec(line.trim());
    if (service) units[service[1]] = service[2] || "unknown";
    const version = /^version\s+(\S+)\s+(.+)$/.exec(line.trim());
    if (version) versions[version[1]] = version[2].trim();
  }
  const engine = (names: string[], version: string): EngineState => {
    const states = names.map((name) => units[name]).filter(Boolean);
    if (states.includes("active")) return { state: "running", version };
    if (states.some((value) => ["inactive", "failed", "activating", "deactivating"].includes(value))) return { state: "stopped", version };
    return { state: version ? "unknown" : "missing", version };
  };
  const shortVersion = (value = "") => (/(\d+\.\d+(?:\.\d+)?)/.exec(value)?.[1] || "") + (/mariadb/i.test(value) ? " MariaDB" : "");
  return {
    mysql: engine(["mysqld", "mysql", "mariadb"], shortVersion(versions.mysql)),
    postgresql: engine(["postgresql"], shortVersion(versions.postgresql)),
    redis: engine(["redis", "redis-server"], (/v=(\d+\.\d+\.\d+)/.exec(versions.redis || "")?.[1]) || ""),
  };
}

function databaseErrorMessage(error: unknown, t: ReturnType<typeof useI18n>["t"], tx: ReturnType<typeof useI18n>["tx"]) {
  const raw = error instanceof Error ? error.message : String(error || "");
  if (/not installed|client is unavailable/i.test(raw)) return tx("这台主机没有安装对应的数据库客户端或服务。", "The database client or server is not installed on this host.");
  if (/access denied|1045|password authentication failed|no password supplied|database authentication failed/i.test(raw)) return tx("用户名或密码不正确（Access denied）。", "Wrong username or password (access denied).");
  if (/can't connect|2002|2003|connection refused/i.test(raw)) return tx("连接不到数据库，请确认服务正在运行、端口正确。", "Cannot reach the database; check that it runs and the port is right.");
  return errorMessage(error, t);
}

function credentialKey(hostId: string, engine: Engine = "mysql") {
  return engine === "mysql" ? `server-panel-db-credential:${hostId}` : `server-panel-db-credential:${engine}:${hostId}`;
}

function readSaved(hostId: string, engine: Engine = "mysql"): { credentialId: string; port: number; username: string } | undefined {
  try {
    const value = JSON.parse(window.localStorage.getItem(credentialKey(hostId, engine)) || "null") as { credentialId?: string; port?: number; username?: string } | null;
    return value?.credentialId ? { credentialId: value.credentialId, port: Number(value.port) || Number(engineDefaults[engine].port), username: value.username || "" } : undefined;
  } catch {
    return undefined;
  }
}

function EngineCard({ name, engine, loading }: { name: string; engine?: EngineState; loading: boolean }) {
  const { tx } = useI18n();
  const label = !engine ? "—" : engine.state === "running" ? tx("运行中", "Running") : engine.state === "stopped" ? tx("已停止", "Stopped") : engine.state === "unknown" ? tx("未检测到运行服务", "No running service detected") : tx("未安装", "Not installed");
  const dot = engine?.state === "running" ? "bg-success" : engine?.state === "stopped" ? "bg-warning" : "bg-muted-foreground/40";
  return (
    <div className="flex items-center gap-3 rounded-2xl border border-border/70 bg-card p-4 shadow-elev1">
      <span className="grid h-10 w-10 shrink-0 place-items-center rounded-xl bg-primary/10 text-primary"><Database className="h-5 w-5" /></span>
      <div className="min-w-0">
        <p className="text-sm font-semibold">{name}</p>
        <p className="mt-0.5 flex items-center gap-1.5 text-xs text-muted-foreground">{loading ? <Loader2 className="h-3 w-3 animate-spin" /> : <span className={`h-2 w-2 rounded-full ${dot}`} />}{loading ? tx("检测中", "Checking") : label}{engine?.version ? ` · ${engine.version}` : ""}</p>
      </div>
    </div>
  );
}

type Pending =
  | { kind: "dropDatabase"; name: string }
  | { kind: "dropUser"; name: string }
  | { kind: "password"; name: string }
  | { kind: "createUser" }
  | { kind: "grants"; name: string };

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

  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);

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
  const [tab, setTab] = useState<"databases" | "users" | "ops">("databases");
  const [newDatabase, setNewDatabase] = useState("");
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
  useEffect(() => { setDataDatabase(""); }, [hostId, engine]);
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
  const databaseRows = rows(databases.data?.response, "databases").map((item) => String(item.name || "")).filter(Boolean);
  const userRows = rows(users.data?.response, "users").map((item) => ({ name: String(item.name || item.user || ""), host: String(item.host || "%") })).filter((item) => item.name);
  const userDatabases = databaseRows.filter((name) => !systemDatabases.has(name));

  async function connect() {
    const portValue = Number(login.port);
    if (!login.username.trim() || !login.password || !Number.isInteger(portValue) || portValue < 1 || portValue > 65535) {
      toast(tx("请填写完整", "Fill in the form"), tx("需要用户名、密码和有效端口", "Username, password and a valid port are required"));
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
      toast(tx("已连接 {engine}", "Connected to {engine}", { engine: engineDefaults[engine].label }), `${next.username}@127.0.0.1:${next.port}`);
    } catch (error) {
      if (current()) toast(tx("连接失败", "Connection failed"), databaseErrorMessage(error, t, tx));
    } finally {
      if (current()) setConnecting(false);
    }
  }

  function disconnect() {
    try { window.localStorage.removeItem(credentialKey(hostId, engine)); } catch { /* preference only */ }
    setSwitchingAccount(true);
    setSaved(undefined);
  }

  async function run(action: () => Promise<{ success: boolean }>, done: string) {
    setActing(true);
    try {
      requireSuccess(await action(), t("core.operationFailed"));
      toast(done);
      databases.reload();
      users.reload();
      return true;
    } catch (error) {
      toast(tx("操作失败", "Action failed"), databaseErrorMessage(error, t, tx));
      return false;
    } finally {
      setActing(false);
    }
  }

  const base = { engine, port, credentialId, confirm: true };
  async function createDatabase() {
    const name = newDatabase.trim();
    if (!/^[A-Za-z0-9_]{1,64}$/.test(name)) { toast(tx("库名不合法", "Invalid name"), tx("只能用字母、数字和下划线", "Use letters, digits and underscores")); return; }
    if (await run(() => v8Api.createDatabase(hostId, { ...base, database: name }), tx("数据库已创建", "Database created"))) setNewDatabase("");
  }
  async function createUser() {
    const name = userDraft.name.trim();
    if (!/^[A-Za-z0-9_.-]{1,32}$/.test(name) || userDraft.password.length < 6) { toast(tx("请检查输入", "Check the form"), tx("用户名为字母数字，密码至少 6 位", "Letters/digits for the name, 6+ character password")); return; }
    const ok = await run(() => v8Api.createDatabaseUser(hostId, { ...base, database: "", user: name, password: userDraft.password }), tx("用户已创建", "User created"));
    if (ok && userDraft.database) await run(() => v8Api.updateDatabaseUserPermissions(hostId, name, { ...base, database: userDraft.database, user: name, permission: userDraft.permission, action: "grant" }), tx("已授权", "Granted"));
    if (ok) { setUserDraft({ name: "", password: "", database: "", permission: "ALL PRIVILEGES" }); setPending(null); }
  }
  async function confirmPending() {
    if (!pending) return;
    if (pending.kind === "dropDatabase") {
      const name = pending.name;
      if (backupBeforeDrop && !(await run(() => v8Api.createDatabaseBackup(hostId, { ...base, database: name }), tx("已备份 {name}", "Backed up {name}", { name })))) return;
      if (await run(() => v8Api.deleteDatabase(hostId, name, { confirm: true }, { query }), tx("数据库已删除", "Database deleted"))) setPending(null);
    }
    else if (pending.kind === "dropUser") { if (await run(() => v8Api.deleteDatabaseUser(hostId, pending.name, { confirm: true }, { query }), tx("用户已删除", "User deleted"))) setPending(null); }
    else if (pending.kind === "password") {
      if (newPassword.length < 6) { toast(tx("密码至少 6 位", "Use at least 6 characters")); return; }
      if (await run(() => v8Api.updateDatabaseUserPassword(hostId, pending.name, { password: newPassword, confirm: true, engine, port, credentialId }), tx("密码已修改", "Password changed"))) { setNewPassword(""); setPending(null); }
    }
  }
  async function changeGrant(action: "grant" | "revoke") {
    if (pending?.kind !== "grants" || !grantDraft.database) return;
    if (await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database: grantDraft.database, user: pending.name, permission: grantDraft.permission, action }), action === "grant" ? tx("已授权", "Granted") : tx("已撤销", "Revoked"))) permissions.reload();
  }

  const current = engines?.[engine];
  const postgresAvailable = engines?.postgresql && engines.postgresql.state !== "missing";
  if (connected && dataDatabase) return <DatabaseDataBrowser key={`${hostId}:${engine}:${dataDatabase}`} hostId={hostId} database={dataDatabase} credentialId={credentialId} port={port} engine={engine} onClose={() => setDataDatabase("")} />;
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-0">
          <h2 className="text-xl font-semibold tracking-tight">{t("nav.database.label")}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{tx("查看数据库服务状态，管理 MySQL / MariaDB 和 PostgreSQL 的库和用户。", "Database service status, and databases and users of MySQL / MariaDB and PostgreSQL.")}</p>
        </div>
        <div className="ml-auto flex flex-wrap gap-2">
          {onBack && <Button variant="outline" size="sm" onClick={onBack}><ArrowLeft className="h-4 w-4" />{tx("返回", "Back")}</Button>}
          {!preferredHostId && (
            <select aria-label={t("common.selectHost")} value={hostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-9 rounded-lg border bg-background px-3 text-sm">
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}
            </select>
          )}
          <Button variant="outline" size="sm" onClick={() => { status.reload(); databases.reload(); users.reload(); }}><RefreshCw className={`h-4 w-4 ${status.loading ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>
        </div>
      </div>
      {!ready && <HostAvailabilityNotice state={availabilityState} message={message} />}

      <section className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(220px,1fr))]">
        <EngineCard name="MySQL / MariaDB" engine={engines?.mysql} loading={status.loading} />
        <EngineCard name="PostgreSQL" engine={engines?.postgresql} loading={status.loading} />
        <EngineCard name="Redis" engine={engines?.redis} loading={status.loading} />
      </section>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center gap-3">
            <div className="min-w-0">
              <CardTitle className="flex flex-wrap items-center gap-2"><KeyRound className="h-4 w-4 text-primary" />
                {postgresAvailable || engine === "postgresql" ? (
                  <span role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5 text-sm font-normal">
                    {(["mysql", "postgresql"] as const).map((value) => <button key={value} type="button" role="tab" aria-selected={engine === value} onClick={() => setEngine(value)} className={`h-7 rounded-md px-3 ${engine === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{engineDefaults[value].label}</button>)}
                  </span>
                ) : engineDefaults[engine].label}
              </CardTitle>
              <CardDescription>
                {connected ? tx("已连接：{user}@127.0.0.1:{port}", "Connected as {user}@127.0.0.1:{port}", { user: saved?.username || "—", port }) : configured && databases.loading ? tx("正在验证已保存的数据库连接…", "Verifying the saved database connection…") : tx("填写数据库管理员账号后即可管理库和用户；密码加密保存在面板服务端。", "Sign in with a database admin account; the password is stored encrypted on the panel server.")}
              </CardDescription>
            </div>
            {connected && <Button variant="ghost" size="sm" className="ml-auto" onClick={disconnect}>{tx("更换账号", "Switch account")}</Button>}
          </div>
        </CardHeader>
        <CardContent>
          {!saved && connectionSettings.error && <p role="alert" className="mb-3 text-sm text-destructive">{databaseErrorMessage(connectionSettings.error, t, tx)}</p>}
          {configured && databases.error && <p role="alert" className="mb-3 text-sm text-destructive">{databaseErrorMessage(databases.error, t, tx)}</p>}
          {!connected ? (
            current?.state === "missing" ? (
              <p className="rounded-xl bg-muted/50 p-4 text-sm text-muted-foreground">{tx("这台主机没有检测到 {engine}。可在「应用与软件」中安装后再来管理。", "No {engine} found on this host. Install it from Apps & software first.", { engine: engineDefaults[engine].label })}</p>
            ) : (
              <form className="grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-[1fr_1fr_120px_auto]" onSubmit={(event) => { event.preventDefault(); void connect(); }}>
                <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("管理员用户名", "Admin user")}</span><input className={inputClass} value={login.username} autoComplete="username" onChange={(event) => setLogin({ ...login, username: event.target.value })} /></label>
                <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("密码", "Password")}</span><input className={inputClass} type="password" autoComplete="current-password" value={login.password} onChange={(event) => setLogin({ ...login, password: event.target.value })} /></label>
                <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("端口", "Port")}</span><input className={inputClass} inputMode="numeric" value={login.port} onChange={(event) => setLogin({ ...login, port: event.target.value })} /></label>
                <Button type="submit" className="h-10" disabled={!ready || connecting}>{connecting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("连接", "Connect")}</Button>
              </form>
            )
          ) : (
            <div className="space-y-4">
              <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
                {(engine === "mysql" ? ["databases", "users", "ops"] as const : ["databases", "users"] as const).map((value) => (
                  <button key={value} type="button" role="tab" aria-selected={tab === value} onClick={() => setTab(value)} className={`h-8 rounded-md px-4 text-sm ${tab === value ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>
                    {value === "databases" ? tx("数据库 ({n})", "Databases ({n})", { n: userDatabases.length }) : value === "users" ? tx("用户 ({n})", "Users ({n})", { n: userRows.length }) : tx("运维与性能", "Operations")}
                  </button>
                ))}
              </div>
              {tab === "ops" && engine === "mysql" ? <DatabaseOps hostId={hostId} query={query} base={{ engine: "mysql", port, credentialId }} /> : tab === "databases" ? (
                <>
                  <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => { event.preventDefault(); void createDatabase(); }}>
                    <input className={`${inputClass} max-w-xs`} value={newDatabase} onChange={(event) => setNewDatabase(event.target.value)} placeholder={tx("新数据库名，例如 blog", "New database, e.g. blog")} />
                    <Button type="submit" className="h-10" disabled={acting || !newDatabase.trim()}><Plus className="h-4 w-4" />{tx("创建数据库", "Create database")}</Button>
                  </form>
                  {databases.loading ? <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" /> : databases.error ? <p className="text-sm text-destructive">{databaseErrorMessage(databases.error, t, tx)}</p> : (
                    <Table>
                      <TableHeader><TableRow><TableHead>{tx("数据库", "Database")}</TableHead><TableHead>{tx("类型", "Type")}</TableHead><TableHead className="text-right">{tx("操作", "Actions")}</TableHead></TableRow></TableHeader>
                      <TableBody>
                        {databaseRows.map((name) => (
                          <TableRow key={name}>
                            <TableCell className="font-mono text-[13px] font-medium">{engine === "mysql" && !systemDatabases.has(name) ? <button type="button" disabled={!rowsSupported} title={!rowsSupported ? tx("升级此主机的 Agent 后可管理表数据", "Upgrade this host's Agent to manage table data") : undefined} className="cursor-pointer text-left text-primary hover:underline disabled:cursor-not-allowed disabled:text-muted-foreground" onClick={() => setDataDatabase(name)}>{name}</button> : name}</TableCell>
                            <TableCell className="text-xs text-muted-foreground">{systemDatabases.has(name) ? tx("系统库", "System") : tx("业务库", "User")}</TableCell>
                            <TableCell className="text-right">{!systemDatabases.has(name) && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => { setBackupBeforeDrop(true); setPending({ kind: "dropDatabase", name }); }}><Trash2 className="h-3.5 w-3.5" />{tx("删除", "Delete")}</Button>}</TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                </>
              ) : (
                <>
                  <Button onClick={() => setPending({ kind: "createUser" })} disabled={acting}><Plus className="h-4 w-4" />{tx("创建用户", "Create user")}</Button>
                  {users.loading ? <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" /> : users.error ? <p className="text-sm text-destructive">{databaseErrorMessage(users.error, t, tx)}</p> : (
                    <Table>
                      <TableHeader><TableRow><TableHead>{tx("用户", "User")}</TableHead><TableHead>{engine === "postgresql" ? tx("类型", "Kind") : tx("允许来源", "Host")}</TableHead><TableHead className="text-right">{tx("操作", "Actions")}</TableHead></TableRow></TableHeader>
                      <TableBody>
                        {userRows.map((item) => (
                          <TableRow key={`${item.name}@${item.host}`}>
                            <TableCell className="font-mono text-[13px] font-medium">{item.name}</TableCell>
                            <TableCell className="font-mono text-xs text-muted-foreground">{engine === "postgresql" ? (item.host === "superuser" ? tx("超级用户", "Superuser") : tx("普通用户", "Login role")) : item.host}</TableCell>
                            <TableCell>
                              <div className="flex justify-end gap-1">
                                {(item.host === "%" || engine === "postgresql") && <Button size="sm" variant="ghost" onClick={() => { setGrantDraft({ database: userDatabases[0] || "", permission: "ALL PRIVILEGES" }); setPending({ kind: "grants", name: item.name }); }}>{tx("权限", "Grants")}</Button>}
                                {(item.host === "%" || engine === "postgresql") && <Button size="sm" variant="ghost" onClick={() => { setNewPassword(""); setPending({ kind: "password", name: item.name }); }}>{tx("改密码", "Password")}</Button>}
                                {(item.host === "%" || engine === "postgresql" && item.host !== "superuser") && item.name !== saved?.username && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => setPending({ kind: "dropUser", name: item.name })}>{tx("删除", "Delete")}</Button>}
                              </div>
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                  <p className="text-xs text-muted-foreground">{engine === "postgresql" ? tx("授权某个库时，该用户会成为这个库的所有者，可以在里面建表和读写数据。远程登录还取决于 pg_hba.conf。", "Granting a database makes the user its owner, able to create tables and read/write data. Remote logins also depend on pg_hba.conf.") : tx("面板创建的用户允许任意来源（%）登录；仅本机账号（localhost）只读显示。", "Users created here may connect from any host (%); localhost-only accounts are shown read-only.")}</p>
                </>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && !acting && setPending(null)}>
        <DialogContent>
          {pending?.kind === "createUser" && (
            <>
              <DialogHeader><DialogTitle>{tx("创建数据库用户", "Create database user")}</DialogTitle><DialogDescription>{tx("可以顺便授予某个库的权限。", "Optionally grant access to one database.")}</DialogDescription></DialogHeader>
              <div className="space-y-3">
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("用户名", "Username")}</span><input className={inputClass} value={userDraft.name} onChange={(event) => setUserDraft({ ...userDraft, name: event.target.value })} /></label>
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("密码", "Password")}</span><input className={inputClass} type="password" autoComplete="new-password" value={userDraft.password} onChange={(event) => setUserDraft({ ...userDraft, password: event.target.value })} /></label>
                <div className="grid grid-cols-2 gap-3">
                  <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("授权数据库", "Database")}</span><select className={inputClass} value={userDraft.database} onChange={(event) => setUserDraft({ ...userDraft, database: event.target.value })}><option value="">{tx("暂不授权", "None")}</option>{userDatabases.map((name) => <option key={name}>{name}</option>)}</select></label>
                  <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("权限", "Privilege")}</span><select className={inputClass} disabled={!userDraft.database} value={userDraft.permission} onChange={(event) => setUserDraft({ ...userDraft, permission: event.target.value })}><option value="ALL PRIVILEGES">{tx("全部权限", "All")}</option>{engine === "mysql" && <option value="SELECT">{tx("只读 (SELECT)", "Read (SELECT)")}</option>}</select></label>
                </div>
                <div className="flex justify-end gap-2 pt-1"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button onClick={() => void createUser()} disabled={acting}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("创建", "Create")}</Button></div>
              </div>
            </>
          )}
          {pending?.kind === "grants" && (
            <>
              <DialogHeader><DialogTitle>{tx("{name} 的权限", "Grants for {name}", { name: pending.name })}</DialogTitle><DialogDescription>{tx("当前授权如下，可按库授予或撤销。", "Current grants; grant or revoke per database.")}</DialogDescription></DialogHeader>
              <div className="space-y-3">
                <div className="max-h-40 overflow-auto rounded-lg bg-muted/40 p-3 font-mono text-xs leading-5">
                  {permissions.loading ? tx("加载中…", "Loading…") : permissions.error ? databaseErrorMessage(permissions.error, t, tx) : rows(permissions.data?.response, "permissions").map((item, index) => <div key={index}>{String(item.name || "")}</div>)}
                </div>
                <div className="grid grid-cols-2 gap-3">
                  <select className={inputClass} value={grantDraft.database} onChange={(event) => setGrantDraft({ ...grantDraft, database: event.target.value })}>{userDatabases.map((name) => <option key={name}>{name}</option>)}</select>
                  <select className={inputClass} value={grantDraft.permission} onChange={(event) => setGrantDraft({ ...grantDraft, permission: event.target.value })}><option value="ALL PRIVILEGES">{tx("全部权限", "All")}</option>{engine === "mysql" && <><option value="SELECT">SELECT</option><option value="INSERT">INSERT</option><option value="UPDATE">UPDATE</option><option value="DELETE">DELETE</option></>}</select>
                </div>
                <div className="flex justify-end gap-2"><Button variant="outline" onClick={() => void changeGrant("revoke")} disabled={acting || !grantDraft.database}>{tx("撤销", "Revoke")}</Button><Button onClick={() => void changeGrant("grant")} disabled={acting || !grantDraft.database}>{tx("授予", "Grant")}</Button></div>
              </div>
            </>
          )}
          {pending?.kind === "password" && (
            <>
              <DialogHeader><DialogTitle>{tx("修改 {name} 的密码", "Change password for {name}", { name: pending.name })}</DialogTitle><DialogDescription>{tx("新密码立即生效。", "Takes effect immediately.")}</DialogDescription></DialogHeader>
              <input className={inputClass} type="password" autoComplete="new-password" value={newPassword} onChange={(event) => setNewPassword(event.target.value)} placeholder={tx("新密码（至少 6 位）", "New password (6+ chars)")} />
              <div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button onClick={() => void confirmPending()} disabled={acting}>{t("common.confirm")}</Button></div>
            </>
          )}
          {(pending?.kind === "dropDatabase" || pending?.kind === "dropUser") && (
            <>
              <DialogHeader><DialogTitle>{pending.kind === "dropDatabase" ? tx("删除数据库", "Delete database") : tx("删除用户", "Delete user")}</DialogTitle><DialogDescription>{pending.kind === "dropDatabase" ? tx("将永久删除数据库 {name} 及其全部数据，建议先到「备份」中备份。", "Permanently deletes {name} and all its data; back it up first.", { name: pending.name }) : tx("将删除数据库用户 {name}。", "Deletes the database user {name}.", { name: pending.name })}</DialogDescription></DialogHeader>
              {pending.kind === "dropDatabase" && <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={backupBeforeDrop} onChange={(event) => setBackupBeforeDrop(event.target.checked)} />{tx("删除前先备份（备份失败则不删除，可在备份中恢复）", "Back up before deleting (cancels on failure; restorable from backups)")}</label>}
              <div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button variant="destructive" onClick={() => void confirmPending()} disabled={acting}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("删除", "Delete")}</Button></div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
