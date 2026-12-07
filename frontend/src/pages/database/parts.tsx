// What the database page uses: engines, their states and saved credentials.
import { Database, Loader2 } from "lucide-react";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import "@/i18n/pages/parts";

type Row = Record<string, unknown>;

type EngineState = { state: "running" | "stopped" | "missing" | "unknown"; version: string };

export type DatabaseEngines = { mysql: EngineState; postgresql: EngineState; redis: EngineState; mongodb: EngineState };

export const systemDatabases = new Set(["information_schema", "mysql", "performance_schema", "sys", "postgres", "template0", "template1"]);

export type Engine = "mysql" | "postgresql";

export const engineDefaults: Record<Engine, { username: string; port: string; label: string }> = {
  mysql: { username: "root", port: "3306", label: "MySQL / MariaDB" },
  postgresql: { username: "postgres", port: "5432", label: "PostgreSQL" },
};

export const inputClass = "h-10 w-full rounded-lg border bg-background px-3 text-sm";

export function requireSuccess<T extends { success: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function rows(value: unknown, key: string): Row[] {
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
    mongodb: engine(["mongod", "mongodb"], (/v(\d+\.\d+\.\d+)/.exec(versions.mongodb || "")?.[1]) || ""),
  };
}

export function databaseErrorMessage(error: unknown, t: ReturnType<typeof useI18n>["t"], tx: ReturnType<typeof useI18n>["tx"]) {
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

export function credentialKey(hostId: string, engine: Engine = "mysql") {
  return engine === "mysql" ? `server-panel-db-credential:${hostId}` : `server-panel-db-credential:${engine}:${hostId}`;
}

export function readSaved(hostId: string, engine: Engine = "mysql"): { credentialId: string; port: number; username: string } | undefined {
  try {
    const value = JSON.parse(window.localStorage.getItem(credentialKey(hostId, engine)) || "null") as { credentialId?: string; port?: number; username?: string } | null;
    return value?.credentialId ? { credentialId: value.credentialId, port: Number(value.port) || Number(engineDefaults[engine].port), username: value.username || "" } : undefined;
  } catch {
    return undefined;
  }
}

export function EngineCard({ name, engine, loading }: { name: string; engine?: EngineState; loading: boolean }) {
  const { t } = useI18n();
  const label = !engine ? "—" : engine.state === "running" ? t("parts.running") : engine.state === "stopped" ? t("parts.stopped") : engine.state === "unknown" ? t("parts.noRunningServiceDetected") : t("parts.notInstalled");
  const dot = engine?.state === "running" ? "bg-success" : engine?.state === "stopped" ? "bg-warning" : "bg-muted-foreground/40";
  return (
    <div className="flex items-center gap-3 rounded-2xl border border-border/70 bg-card p-4 shadow-elev1">
      <span className="grid h-10 w-10 shrink-0 place-items-center rounded-xl bg-primary/10 text-primary"><Database className="h-5 w-5" /></span>
      <div className="min-w-0">
        <p className="text-sm font-semibold">{name}</p>
        <p className="mt-0.5 flex items-center gap-1.5 text-xs text-muted-foreground">{loading ? <Loader2 className="h-3 w-3 animate-spin" /> : <span className={`h-2 w-2 rounded-full ${dot}`} />}{loading ? t("parts.checking") : label}{engine?.version ? ` · ${engine.version}` : ""}</p>
      </div>
    </div>
  );
}

export type Pending =
  | { kind: "dropDatabase"; name: string }
  | { kind: "dropUser"; name: string }
  | { kind: "password"; name: string }
  | { kind: "createUser" }
  | { kind: "grants"; name: string };
