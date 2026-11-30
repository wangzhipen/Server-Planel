// Finding the sites, databases and Docker volumes no backup covers.
import { v8Api, type V8BackupPolicy, type V8BackupSource, type V8HostOperationRequest } from "@/api/v8";
import { databasePolicy } from "@/pages/backup-defaults";
import { parseDatabaseEngines, rows, systemDatabases, type Engine } from "@/pages/database/parts";
import { operationResponseSucceeded, record } from "@/pages/operations/shared";
import { parseWebsiteList } from "@/pages/operations/website-parsers";
import { siteCovered, sitePolicy } from "@/pages/website-backup";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;
type Source = Partial<V8BackupSource>;

export type Found =
  | { kind: "site"; hostId: string; name: string; path: string }
  | { kind: "database"; hostId: string; name: string; engine: Engine; port: number; credentialId: string }
  | { kind: "volume"; hostId: string; name: string; path: string; usedBy: string[]; size: string };
/** What could not be looked at: a database server the panel has no account for, or a host that did not answer. */
export type Unchecked = { hostId: string; what: "sites" | "databases" | "volumes" | "login" | "host" };
export type HostScan = { found: Found[]; unchecked: Unchecked[] };

export const foundKey = (item: Found) => `${item.kind}:${item.hostId}:${item.kind === "database" ? item.engine : ""}:${item.name}`;

/** An enabled policy that packs a whole folder covers everything under it. */
function folderCovered(sources: Source[], hostId: string, path: string) {
  const clean = path.replace(/\/+$/, "");
  return sources.some((source) => {
    if (source.kind !== "files" || source.hostId !== hostId || source.includes?.length) return false;
    const root = (source.path || "").replace(/\/+$/, "");
    if (clean === root) return true;
    return clean.startsWith(`${root}/`) && !(source.excludes || []).length;
  });
}

export function covered(item: Found, sources: Source[]): boolean {
  if (item.kind === "database") return sources.some((source) => source.kind === "database" && source.hostId === item.hostId && source.database === item.name && (source.engine === item.engine || (item.engine === "mysql" && source.engine === "mariadb")));
  if (item.kind === "site" && sources.some((source) => siteCovered(source, item.hostId, item.path, item.name))) return true;
  return folderCovered(sources, item.hostId, item.path);
}

/** Volumes nobody named or uses hold nothing anyone would look for. */
export function volumeMatters(volume: { name: string; driver: string; mountpoint: string; usedBy?: string[] }) {
  if (volume.driver !== "local" || !volume.mountpoint.startsWith("/")) return false;
  return !/^[0-9a-f]{64}$/.test(volume.name) || (volume.usedBy || []).length > 0;
}

export function policyFor(item: Found, tx: Tx): V8BackupPolicy {
  if (item.kind === "site") return sitePolicy(item.hostId, item.name, item.path, tx);
  if (item.kind === "database") return databasePolicy({ hostId: item.hostId, engine: item.engine, port: item.port, credentialId: item.credentialId, database: item.name }, tx);
  const name = item.name.length > 40 ? item.name.slice(0, 12) : item.name;
  const source: V8BackupSource = { id: `volume-${item.hostId}-${item.name}`.slice(0, 120), kind: "files", name, path: item.path, engine: "", port: 0, database: "", credentialId: "", hostId: item.hostId, applicationInstanceId: "", includes: [], excludes: [] };
  return { id: "", name, source, storageId: "local", schedule: "daily", cron: "", retentionCount: 7, maxAgeDays: 7, enabled: true } as V8BackupPolicy;
}

async function operation(hostId: string, area: string, action: string) {
  const result = record((await v8Api.runHostOperation(hostId, area, { area, action } as V8HostOperationRequest)).result);
  return String(result.output || "");
}

/** Looks through one host. Each part fails on its own. */
export async function scanHost(hostId: string, docker: boolean): Promise<HostScan> {
  const base = `/api/v8/hosts/${encodeURIComponent(hostId)}`;
  const scan: HostScan = { found: [], unchecked: [] };
  const part = async (what: Unchecked["what"], run: () => Promise<void>) => {
    try { await run(); } catch (error) {
      // No Docker here is an answer, not a failure.
      if (what !== "volumes" || !/not installed|needs a Linux|not found/i.test(String(error instanceof Error ? error.message : error))) scan.unchecked.push({ hostId, what });
    }
  };
  await part("sites", async () => {
    const response = await v8Api.runHostOperation(hostId, "website", { area: "website", action: "list" } as V8HostOperationRequest);
    if (!operationResponseSucceeded(response as unknown as Record<string, unknown>, "website", "list")) throw new Error("website list");
    for (const site of parseWebsiteList(String(record(response.result).output || "")).sites) {
      // A proxy has no files of its own, unless it was given a folder.
      if (site.root && !site.proxy && !site.k8s) scan.found.push({ kind: "site", hostId, name: site.domain, path: site.root });
    }
  });
  await part("databases", async () => {
    const engines = parseDatabaseEngines(await operation(hostId, "database", "status"));
    for (const engine of ["mysql", "postgresql"] as const) {
      const { connection } = await v8Api.call<{ connection?: { credentialId: string; port: number } | null }>("GET", `${base}/database/connection?engine=${engine}`);
      if (!connection) {
        if (engines[engine].state === "running") scan.unchecked.push({ hostId, what: "login" });
        continue;
      }
      try {
        const query = `?engine=${engine}&port=${connection.port}&credentialId=${encodeURIComponent(connection.credentialId)}`;
        const response = await v8Api.listDatabaseDatabases(hostId, { query });
        if (!response.success) throw new Error("databases");
        for (const row of rows(response.response, "databases")) {
          const name = String(row.name || "");
          if (name && !systemDatabases.has(name)) scan.found.push({ kind: "database", hostId, name, engine, port: connection.port, credentialId: connection.credentialId });
        }
      } catch {
        scan.unchecked.push({ hostId, what: "login" });
      }
    }
  });
  if (docker) await part("volumes", async () => {
    const response = await v8Api.call<{ volumes?: { name: string; driver: string; mountpoint: string; size: string; usedBy: string[] }[] }>("GET", `${base}/docker/volumes`);
    for (const volume of response.volumes || []) {
      if (volumeMatters(volume)) scan.found.push({ kind: "volume", hostId, name: volume.name, path: volume.mountpoint, usedBy: volume.usedBy || [], size: volume.size || "" });
    }
  });
  // Nothing answered: that is one host, not three problems.
  if (!scan.found.length && scan.unchecked.some((item) => item.what === "sites") && scan.unchecked.some((item) => item.what === "databases")) scan.unchecked = [{ hostId, what: "host" }];
  return scan;
}
