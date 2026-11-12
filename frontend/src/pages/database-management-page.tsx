import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, Database, KeyRound, Loader2, Plus, RefreshCw, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { hasCapabilityMatrix } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { DatabaseOps } from "@/pages/database-ops";
import { RedisManager } from "@/pages/redis-manager";
import { DatabaseDataBrowser } from "@/pages/database-data-browser";
import { DatabaseSQL } from "@/pages/database-sql";
import { GrantsEditor, PgGrantsEditor, PG_LEVELS, PRESETS } from "@/pages/database-grants";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ensureDatabaseBackup } from "@/pages/backup-defaults";
import { DatabaseCreateWizard, type DatabaseDraft } from "@/pages/database-create-wizard";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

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
    const states = Object.entries(units).filter(([name]) => names.some((prefix) => name === prefix || name.startsWith(`${prefix}-`) || name.startsWith(`${prefix}@`))).map(([, state]) => state);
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
  if (/1146|doesn't exist|does not exist/i.test(raw) && /table|relation/i.test(raw)) return tx("表不存在：{raw}", "Table does not exist: {raw}", { raw });
  if (/1049|unknown database/i.test(raw)) return tx("数据库不存在：{raw}", "Database does not exist: {raw}", { raw });
  if (/1044|1142|command denied|permission denied|insufficient privilege/i.test(raw)) return tx("权限不足：当前账号没有这项操作的权限（{raw}）", "Permission denied for this account ({raw})", { raw });
  if (/timed out|timeout/i.test(raw)) return tx("执行超时：数据库或主机响应太慢，请稍后重试。", "Timed out: the database or host is slow; retry shortly.");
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
  const [tab, setTab] = useState<"databases" | "users" | "ops" | "sql">("databases");
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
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
      toast(tx("操作失败", "Action failed"), errorMessage(error, t));
      return false;
    }
  }

  const base = { engine, port, credentialId, confirm: true };
  /** The wizard's last step. Once the database exists, a user or backup that
   * cannot be set up is reported, never a reason to call the creation failed. */
  async function createDatabaseFrom(draft: DatabaseDraft) {
    const name = draft.name;
    await act(() => v8Api.createDatabase(hostId, { ...base, database: name }), tx("数据库已创建", "Database created"));
    setCreatingDatabase(false);
    if (draft.user.name) {
      const user = draft.user.name;
      if (await run(() => v8Api.createDatabaseUser(hostId, { ...base, database: "", user, password: draft.user.password }), tx("用户已创建", "User created")))
        await run(() => v8Api.updateDatabaseUserPermissions(hostId, user, { ...base, database: name, user, permission: draft.user.permission, action: "grant" }), tx("已授权 {user} 使用 {name}", "{user} can use {name}", { user, name }));
    }
    if (!draft.backup) return;
    try {
      if (await ensureDatabaseBackup({ hostId, engine, port, credentialId, database: name }, tx) === "created") toast(tx("已开启每日备份", "Daily backup on"), tx("{name} 每天备份一次，保留 7 份；可在备份中心修改或推送到异地。", "{name} is backed up daily, 7 copies kept; change it or push it off-site in the backup center.", { name }));
    } catch (error) {
      toast(tx("数据库已创建，但每日备份没有开启", "Database created, but the daily backup is not on"), databaseErrorMessage(error, t, tx));
    }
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
  if (connected && dataDatabase) return <DatabaseDataBrowser key={`${hostId}:${engine}:${port}:${credentialId}:${dataDatabase}`} hostId={hostId} database={dataDatabase} credentialId={credentialId} port={port} engine={engine} onClose={() => setDataDatabase("")} />;
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end gap-3">
        <div className="min-w-0">
          <p className="text-2xl font-semibold tracking-tight">{t("nav.database.label")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{tx("查看数据库服务状态，管理 MySQL / MariaDB 和 PostgreSQL 的库和用户。", "Database service status, and databases and users of MySQL / MariaDB and PostgreSQL.")}</p>
        </div>
        <PageBarActions className="ml-auto flex flex-wrap gap-2">
          {onBack && <Button variant="outline" size="sm" onClick={onBack}><ArrowLeft className="h-4 w-4" />{tx("返回", "Back")}</Button>}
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
      </section>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-center gap-3">
            <div className="min-w-0">
              <CardTitle className="flex flex-wrap items-center gap-2"><KeyRound className="h-4 w-4 text-primary" />
                {postgresAvailable || engine === "postgresql" ? (
                  <span role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5 text-sm font-normal">
                    {(["mysql", "postgresql"] as const).map((value) => <PlainButton key={value} type="button" role="tab" aria-selected={engine === value} onClick={() => setEngine(value)} className={`h-7 rounded-md px-3 ${engine === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{engineDefaults[value].label}</PlainButton>)}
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
              <div className="grid gap-5 rounded-2xl border bg-muted/20 p-4 sm:p-5 md:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)]">
                <div className="space-y-3">
                  <span className="grid h-11 w-11 place-items-center rounded-xl bg-primary/10 text-primary"><KeyRound className="h-5 w-5" /></span>
                  <p className="text-base font-semibold">{tx("连接 {engine}", "Connect to {engine}", { engine: engineDefaults[engine].label })}</p>
                  <ul className="space-y-1.5 text-xs leading-relaxed text-muted-foreground">
                    <li>· {tx("面板经主机 Agent 连接本机 127.0.0.1，不需要对外开放数据库端口。", "The panel connects to 127.0.0.1 through the host's Agent; the port need not be public.")}</li>
                    <li>· {tx("密码加密保存在面板服务端，换浏览器也不用重新输入。", "The password is stored encrypted on the panel server, so other browsers don't ask again.")}</li>
                    <li>· {tx("连接后可浏览每个库和表、增删改数据、管理用户与权限。", "Once connected: browse every database and table, edit rows, manage users and privileges.")}</li>
                  </ul>
                </div>
                <form className="grid content-start gap-3 sm:grid-cols-[minmax(0,1fr)_7rem]" onSubmit={(event) => { event.preventDefault(); void connect(); }}>
                  <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("管理员用户名", "Admin user")}</span><Input className={inputClass} value={login.username} autoComplete="username" onChange={(event) => setLogin({ ...login, username: event.target.value })} /></label>
                  <label className="space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("端口", "Port")}</span><Input className={inputClass} inputMode="numeric" value={login.port} onChange={(event) => setLogin({ ...login, port: event.target.value })} /></label>
                  <label className="space-y-1.5 text-sm sm:col-span-2"><span className="text-muted-foreground">{tx("密码", "Password")}</span><Input className={inputClass} type="password" autoComplete="current-password" value={login.password} onChange={(event) => setLogin({ ...login, password: event.target.value })} placeholder={engine === "mysql" ? tx("安装时设置的 root 密码", "The root password set at install") : tx("postgres 用户的密码", "Password of the postgres user")} /></label>
                  <Button type="submit" className="h-10 sm:col-span-2" disabled={!ready || connecting}>{connecting && <Loader2 className="h-4 w-4 animate-spin" />}{connecting ? tx("正在验证…", "Checking…") : tx("连接", "Connect")}</Button>
                </form>
              </div>
            )
          ) : (
            <div className="space-y-4">
              <div role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5">
                {(["databases", "users", ...(engine === "mysql" ? ["ops"] : []), ...(isAdmin ? ["sql"] : [])] as Array<typeof tab>).map((value) => (
                  <PlainButton key={value} type="button" role="tab" aria-selected={tab === value} onClick={() => setTab(value)} className={`h-8 rounded-md px-4 text-sm ${tab === value ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground"}`}>
                    {value === "databases" ? tx("数据库 ({n})", "Databases ({n})", { n: userDatabases.length }) : value === "users" ? tx("用户 ({n})", "Users ({n})", { n: userRows.length }) : value === "sql" ? tx("SQL 查询", "SQL") : tx("运维与性能", "Operations")}
                  </PlainButton>
                ))}
              </div>
              {tab === "sql" && isAdmin ? <DatabaseSQL hostId={hostId} engine={engine} port={port} credentialId={credentialId} databases={userDatabases} /> : tab === "ops" && engine === "mysql" ? <DatabaseOps hostId={hostId} query={query} base={{ engine: "mysql", port, credentialId }} /> : tab === "databases" ? (
                <>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button disabled={acting} onClick={() => setCreatingDatabase(true)}><Plus className="h-4 w-4" />{tx("新建数据库", "New database")}</Button>
                  </div>
                  {databases.loading ? <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" /> : databases.error ? <p className="text-sm text-destructive">{databaseErrorMessage(databases.error, t, tx)}</p> : (
                    <div className="overflow-x-auto rounded-xl border">
                    <Table>
                      <TableHeader><TableRow className="bg-muted/30"><TableHead>{tx("数据库", "Database")}</TableHead>{engine === "mysql" && <><TableHead className="text-right">{tx("表", "Tables")}</TableHead><TableHead className="text-right">{tx("约行数", "≈ Rows")}</TableHead><TableHead className="text-right">{tx("大小", "Size")}</TableHead><TableHead className="max-md:hidden">{tx("字符集", "Collation")}</TableHead></>}<TableHead className="text-right">{tx("操作", "Actions")}</TableHead></TableRow></TableHeader>
                      <TableBody>
                        {[...databaseRows].sort((left, right) => Number(systemDatabases.has(left)) - Number(systemDatabases.has(right)) || left.localeCompare(right)).map((name) => {
                          const stats = schemaStats.get(name);
                          const system = systemDatabases.has(name);
                          const browsable = engine === "mysql" && !system && rowsSupported;
                          return (
                            <TableRow key={name} className={system ? "text-muted-foreground" : undefined}>
                              <TableCell>
                                <div className="flex items-center gap-2">
                                  <Database className={`h-4 w-4 shrink-0 ${system ? "text-muted-foreground/60" : "text-primary"}`} />
                                  {browsable ? <PlainButton type="button" className="truncate text-left font-mono text-body-sm font-medium text-primary hover:underline" onClick={() => setDataDatabase(name)}>{name}</PlainButton> : <span className="truncate font-mono text-body-sm font-medium">{name}</span>}
                                  {system && <span className="shrink-0 rounded bg-muted px-1.5 text-micro">{tx("系统库", "System")}</span>}
                                </div>
                              </TableCell>
                              {engine === "mysql" && <>
                                <TableCell className="whitespace-nowrap text-right tabular-nums">{system ? "—" : stats ? stats.tables : schemaLoading ? "…" : 0}</TableCell>
                                <TableCell className="whitespace-nowrap text-right tabular-nums">{system ? "—" : stats ? stats.rows.toLocaleString() : schemaLoading ? "…" : 0}</TableCell>
                                <TableCell className="whitespace-nowrap text-right tabular-nums">{system ? "—" : stats ? formatBytes(stats.bytes) : schemaLoading ? "…" : "0 B"}</TableCell>
                                <TableCell className="font-mono text-xs text-muted-foreground max-md:hidden">{stats?.collation || "—"}</TableCell>
                              </>}
                              <TableCell className="text-right">
                                <div className="flex justify-end gap-1">
                                  {browsable && <Button size="sm" variant="ghost" onClick={() => setDataDatabase(name)}>{tx("浏览", "Browse")}</Button>}
                                  {engine === "mysql" && !system && !rowsSupported && <span className="self-center text-xs text-muted-foreground" title={tx("升级此主机的 Agent 后可浏览和编辑表数据", "Upgrade this host's Agent to browse and edit table data")}>{tx("需升级 Agent", "Upgrade Agent")}</span>}
                                  {!system && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" onClick={() => { setBackupBeforeDrop(true); setPending({ kind: "dropDatabase", name }); }}><Trash2 className="h-3.5 w-3.5" />{tx("删除", "Delete")}</Button>}
                                </div>
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                    </div>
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
                            <TableCell className="font-mono text-body-sm font-medium">{item.name}</TableCell>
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
                  <p className="text-xs text-muted-foreground">{engine === "postgresql" ? tx("每个库可设为只读、读写、全部（所有者）或只连接；只读和读写也覆盖以后新建的表。远程登录还取决于 pg_hba.conf。", "Each database can be read only, read/write, all (owner) or connect only; read levels also cover tables created later. Remote logins also depend on pg_hba.conf.") : tx("面板创建的用户允许任意来源（%）登录；仅本机账号（localhost）只读显示。", "Users created here may connect from any host (%); localhost-only accounts are shown read-only.")}</p>
                </>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      {hostId && ready && !/windows/i.test(String((host as { os?: string } | undefined)?.os || "")) && <RedisManager hostId={hostId} />}

      <Dialog open={creatingDatabase} onOpenChange={(open) => !open && !acting && setCreatingDatabase(false)}>
        <DialogContent className="max-w-xl">
          <DialogHeader><DialogTitle>{tx("新建数据库", "New database")}</DialogTitle><DialogDescription>{tx("三步：库名、访问用户（可跳过）、备份与确认。", "Three steps: name, a user (optional), backup and review.")}</DialogDescription></DialogHeader>
          {creatingDatabase && (engine === "mysql" || engine === "postgresql") && <DatabaseCreateWizard engine={engine} existing={databaseRows} onCancel={() => setCreatingDatabase(false)} onCreate={createDatabaseFrom} />}
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(pending)} onOpenChange={(open) => !open && !acting && setPending(null)}>
        <DialogContent className={pending?.kind === "grants" && engine === "mysql" ? "max-w-2xl" : undefined}>
          {pending?.kind === "createUser" && (
            <>
              <DialogHeader><DialogTitle>{tx("创建数据库用户", "Create database user")}</DialogTitle><DialogDescription>{tx("可以顺便授予某个库的权限。", "Optionally grant access to one database.")}</DialogDescription></DialogHeader>
              <div className="space-y-3">
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("用户名", "Username")}</span><Input className={inputClass} value={userDraft.name} onChange={(event) => setUserDraft({ ...userDraft, name: event.target.value })} /></label>
                <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("密码", "Password")}</span><Input className={inputClass} type="password" autoComplete="new-password" value={userDraft.password} onChange={(event) => setUserDraft({ ...userDraft, password: event.target.value })} /></label>
                <div className="grid grid-cols-2 gap-3">
                  <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("授权数据库", "Database")}</span><Select className={inputClass} value={userDraft.database} onChange={(event) => setUserDraft({ ...userDraft, database: event.target.value })}><option value="">{tx("暂不授权", "None")}</option>{userDatabases.map((name) => <option key={name}>{name}</option>)}</Select></label>
                  <label className="block space-y-1.5 text-sm"><span className="text-muted-foreground">{tx("权限", "Privilege")}</span><Select className={inputClass} disabled={!userDraft.database} value={userDraft.permission} onChange={(event) => setUserDraft({ ...userDraft, permission: event.target.value })}>{engine === "mysql" ? <option value="ALL PRIVILEGES">{tx("全部权限", "All")}</option> : PG_LEVELS.map((level) => <option key={level.id} value={level.id}>{tx(level.zh, level.en)}</option>)}{engine === "mysql" && PRESETS.filter((preset) => preset.id !== "all").map((preset) => <option key={preset.id} value={preset.keys.join(",")}>{tx(preset.zh, preset.en)}</option>)}</Select></label>
                </div>
                <div className="flex justify-end gap-2 pt-1"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button onClick={() => void createUser()} disabled={acting}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("创建", "Create")}</Button></div>
              </div>
            </>
          )}
          {pending?.kind === "grants" && engine === "mysql" && (
            <>
              <DialogHeader><DialogTitle>{tx("{name} 的权限", "Privileges of {name}", { name: pending.name })}</DialogTitle><DialogDescription>{tx("按库勾选权限，或用预设一键设置；保存时只提交改动的部分。", "Tick privileges per database or use a preset; saving sends only what changed.")}</DialogDescription></DialogHeader>
              <GrantsEditor
                user={pending.name}
                lines={rows(permissions.data?.response, "permissions").map((item) => String(item.name || ""))}
                loading={permissions.loading}
                databases={userDatabases}
                busy={acting}
                onApply={async (database, grant, revoke) => {
                  if (revoke.length && !(await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database, user: pending.name, permission: revoke.join(","), action: "revoke" }), tx("已撤销 {n} 项", "Revoked {n}", { n: revoke.length })))) return;
                  if (grant.length) await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database, user: pending.name, permission: grant.join(","), action: "grant" }), tx("已授予 {n} 项", "Granted {n}", { n: grant.length }));
                  permissions.reload();
                }}
              />
            </>
          )}
          {pending?.kind === "grants" && engine !== "mysql" && (
            <>
              <DialogHeader><DialogTitle>{tx("{name} 的权限", "Grants for {name}", { name: pending.name })}</DialogTitle><DialogDescription>{tx("选一个库和权限级别；设置会替换这个库原有的级别。", "Pick a database and a level; it replaces the previous level on that database.")}</DialogDescription></DialogHeader>
              <PgGrantsEditor
                lines={rows(permissions.data?.response, "permissions").map((item) => String(item.name || ""))}
                loading={permissions.loading}
                error={permissions.error ? databaseErrorMessage(permissions.error, t, tx) : undefined}
                databases={userDatabases}
                busy={acting}
                onApply={async (database, action, level) => {
                  const found = PG_LEVELS.find((item) => item.id === level);
                  const label = found ? tx(found.zh, found.en) : level;
                  if (await run(() => v8Api.updateDatabaseUserPermissions(hostId, pending.name, { ...base, database, user: pending.name, permission: level, action }), action === "grant" ? tx("已设为「{level}」", "Set to {level}", { level: label }) : tx("已撤销", "Revoked"))) permissions.reload();
                }}
              />
            </>
          )}
          {pending?.kind === "password" && (
            <>
              <DialogHeader><DialogTitle>{tx("修改 {name} 的密码", "Change password for {name}", { name: pending.name })}</DialogTitle><DialogDescription>{tx("新密码立即生效。", "Takes effect immediately.")}</DialogDescription></DialogHeader>
              <Input className={inputClass} type="password" autoComplete="new-password" value={newPassword} onChange={(event) => setNewPassword(event.target.value)} placeholder={tx("新密码（至少 6 位）", "New password (6+ chars)")} />
              <div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button onClick={() => void confirmPending()} disabled={acting}>{t("common.confirm")}</Button></div>
            </>
          )}
          {(pending?.kind === "dropDatabase" || pending?.kind === "dropUser") && (
            <>
              <DialogHeader><DialogTitle>{pending.kind === "dropDatabase" ? tx("删除数据库", "Delete database") : tx("删除用户", "Delete user")}</DialogTitle><DialogDescription>{pending.kind === "dropDatabase" ? tx("将永久删除数据库 {name} 及其全部数据，建议先到「备份」中备份。", "Permanently deletes {name} and all its data; back it up first.", { name: pending.name }) : tx("将删除数据库用户 {name}。", "Deletes the database user {name}.", { name: pending.name })}</DialogDescription></DialogHeader>
              {pending.kind === "dropDatabase" && <label className="flex items-center gap-2 text-sm"><Checkbox checked={backupBeforeDrop} onChange={(event) => setBackupBeforeDrop(event.target.checked)} />{tx("删除前先备份（备份失败则不删除，可在备份中恢复）", "Back up before deleting (cancels on failure; restorable from backups)")}</label>}
              <div className="flex justify-end gap-2"><Button variant="outline" onClick={() => setPending(null)} disabled={acting}>{t("common.cancel")}</Button><Button variant="destructive" onClick={() => void confirmPending()} disabled={acting}>{acting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("删除", "Delete")}</Button></div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
