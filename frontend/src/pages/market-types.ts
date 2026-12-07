import { localize, listSep } from "@/i18n";
import "@/i18n/pages/market-types";
import { translate } from "@/i18n";

export type Reason = { level: "block" | "dep" | "warn" | "info"; code: string; zh: string; en: string };
export type Need = { app: string; line: string; name: string; zh: string; en: string };
export type LineCheck = { line: string; status: "ok" | "warn" | "deps" | "blocked"; reasons: Reason[]; needs?: Need[]; recommended?: boolean };
export type AppCheck = { id: string; status: "ok" | "warn" | "deps" | "blocked"; lines: LineCheck[]; installed?: string[]; system?: string[] };
export type Req = { minGlibc?: string; minKernel?: string; minMemoryMb?: number; minDiskMb?: number; arch?: string[]; java?: number; gcc?: number; minEl?: number; maxEl?: number; families?: string[]; glibc217?: boolean; minCpus?: number; avx?: boolean };
export type MarketLine = { id: string; label?: string; lts?: boolean; eol?: boolean; versions: string[]; requirements?: Req };
export type Component = { app: string; line: string; role: string; roleEn: string };
export type MarketApp = {
  id: string; name: string; category: string; summary: string; summaryEn: string; website?: string;
  kind: "binary" | "source" | "package" | "installer" | "compose" | "stack";
  lines: MarketLine[]; ports?: number[]; sources?: string[]; checksum: string; requirements?: Req; tags?: string[];
  components?: Component[]; notesZh?: string[]; notesEn?: string[]; images?: string[]; since?: number; web?: boolean; urlPath?: string;
};
export type Category = { id: string; zh: string; en: string };
export type Facts = {
  osPretty?: string; osId?: string; family?: string; kernel?: string; arch?: string; glibc?: string; libc?: string; cpus?: number; memTotalMb?: number; memAvailMb?: number; diskFreeMb?: number;
  gcc?: string; gccToolsets?: number[]; java?: number; marketJava?: number[]; systemd?: boolean; packageManager?: string; root?: boolean; sudo?: boolean; network?: Record<string, boolean>; load1?: number;
  probe?: number; avx?: boolean; docker?: string; compose?: string; dockerRunning?: boolean; k3s?: string; cgroup?: string; dockerDistro?: string;
};
export type Check = { mode: string; facts: Facts; apps: AppCheck[]; checkedAt: string };
export type Installed = { app: string; name: string; category: string; version: string; line: string; kind: string; dir: string; services?: string[]; status?: Record<string, string>; port?: string; reported?: string; installedAt?: string; packages?: string };
export type TaskRow = Record<string, unknown>;

/** Which part of the market a page shows. */
export type MarketScope = "docker" | "stacks" | "software" | "all";

export function inScope(category: string, scope: MarketScope) {
  if (scope === "all") return true;
  if (scope === "docker") return category === "docker";
  if (scope === "stacks") return category === "stack" || category === "cloud";
  return category !== "docker" && category !== "stack" && category !== "cloud";
}

export function kindLabel(kind: string) {
  switch (kind) {
    case "source": return translate("marketTypes.sourceBuild");
    case "package": return translate("marketTypes.repository");
    case "installer": return translate("marketTypes.installer");
    case "compose": return translate("marketTypes.dockerContainer");
    case "stack": return translate("marketTypes.stack");
    default: return translate("marketTypes.binary");
  }
}

export function statusText(status?: string) {
  switch (status) {
    case "ok": return translate("marketTypes.ready");
    case "warn": return translate("marketTypes.readyWarnings");
    case "deps": return translate("marketTypes.needsDependencies");
    case "blocked": return translate("marketTypes.blocked");
    default: return "";
  }
}

export function statusVariant(status?: string) {
  return status === "ok" ? "success" : status === "warn" || status === "deps" ? "warning" : status === "blocked" ? "danger" : "secondary";
}

/** The line's requirements merged over the app's, as the server does. */
export function effectiveReq(app: MarketApp, line?: MarketLine): Req {
  const base = app.requirements || {};
  const own = line?.requirements || {};
  const merged: Req = { ...base };
  for (const [key, value] of Object.entries(own) as Array<[keyof Req, Req[keyof Req]]>) {
    if (value === undefined || value === 0 || value === "" || value === false || (Array.isArray(value) && !value.length)) continue;
    (merged as Record<string, unknown>)[key] = value;
  }
  return merged;
}

function versionAtLeast(have: string | undefined, want: string) {
  if (!have) return undefined;
  const a = have.split(/[.-]/).map((part) => parseInt(part, 10) || 0);
  const b = want.split(/[.-]/).map((part) => parseInt(part, 10) || 0);
  for (let index = 0; index < Math.max(a.length, b.length); index++) {
    const x = a[index] || 0;
    const y = b[index] || 0;
    if (x !== y) return x > y;
  }
  return true;
}

export type ReqRow = { key: string; label: string; need: string; have: string; ok?: boolean; hint?: string };

const mb = (value?: number) => value === undefined ? "?" : value >= 1024 ? `${(value / 1024).toFixed(value % 1024 ? 1 : 0)} GB` : `${value} MB`;

/** Requirement rows: what the app needs next to what the host has. */
export function requirementRows(app: MarketApp, line: MarketLine | undefined, facts?: Facts): ReqRow[] {
  const req = effectiveReq(app, line);
  const f = facts || {};
  const rows: ReqRow[] = [];
  if (req.families?.length) {
    const names: Record<string, string> = { rhel: "RHEL / CentOS / Rocky / OpenCloudOS", debian: "Debian / Ubuntu", ubuntu: "Ubuntu", alpine: "Alpine" };
    rows.push({ key: "os", label: translate("marketTypes.os"), need: req.families.map((item) => names[item] || item).join(listSep()), have: f.osPretty || f.osId || "?", ok: facts ? req.families.includes(f.family || "") || req.families.includes(f.osId || "") : undefined });
  }
  if (req.arch?.length) rows.push({ key: "arch", label: translate("marketTypes.cpuArchitecture"), need: req.arch.join(" / "), have: f.arch || "?", ok: facts && f.arch ? req.arch.includes(f.arch) : undefined });
  if (req.minCpus) rows.push({ key: "cpu", label: translate("marketTypes.cpus"), need: `≥ ${req.minCpus}`, have: f.cpus ? String(f.cpus) : "?", ok: f.cpus ? f.cpus >= req.minCpus : undefined });
  if (req.minMemoryMb) rows.push({ key: "mem", label: translate("marketTypes.memory"), need: `≥ ${mb(req.minMemoryMb)}`, have: f.memTotalMb ? translate("marketTypes.totalFree", { total: mb(f.memTotalMb), avail: mb(f.memAvailMb) }) : "?", ok: f.memTotalMb ? f.memTotalMb >= req.minMemoryMb : undefined });
  if (req.minDiskMb) rows.push({ key: "disk", label: translate("marketTypes.freeDisk"), need: `≥ ${mb(req.minDiskMb)}`, have: f.diskFreeMb !== undefined ? mb(f.diskFreeMb) : "?", ok: f.diskFreeMb !== undefined ? f.diskFreeMb >= req.minDiskMb : undefined });
  if (req.minKernel) rows.push({ key: "kernel", label: translate("marketTypes.linuxKernel"), need: `≥ ${req.minKernel}`, have: f.kernel || "?", ok: versionAtLeast(f.kernel?.split("-")[0], req.minKernel) });
  if (req.minGlibc && app.kind !== "package") {
    const ok = versionAtLeast(f.glibc, req.minGlibc);
    rows.push({ key: "glibc", label: "glibc", need: `≥ ${req.minGlibc}`, have: f.libc === "musl" ? "musl" : f.glibc || "?", ok: ok === false && req.glibc217 && f.arch === "amd64" ? true : ok, hint: ok === false && req.glibc217 ? translate("marketTypes.aCompatibleBuildIs") : undefined });
  }
  if (req.avx) rows.push({ key: "avx", label: translate("marketTypes.avxInstructions"), need: translate("marketTypes.required"), have: f.avx === undefined ? "?" : f.avx ? translate("marketTypes.yes") : translate("marketTypes.no"), ok: f.avx });
  if (app.kind === "compose") rows.push({ key: "docker", label: "Docker + Compose", need: translate("marketTypes.required"), have: f.docker ? `Docker ${f.docker}${f.compose ? ` · Compose ${f.compose}` : translate("marketTypes.noCompose")}` : translate("marketTypes.notInstalled"), ok: facts ? Boolean(f.docker && f.compose) : undefined, hint: !f.docker || !f.compose ? translate("marketTypes.oneClickInstall") : undefined });
  if (req.java) {
    const have = [...new Set([f.java, ...(f.marketJava || [])].filter((value): value is number => Boolean(value)))];
    rows.push({ key: "java", label: "Java", need: `≥ ${req.java}`, have: have.length ? have.map((value) => `Java ${value}`).join(", ") : translate("marketTypes.notInstalled"), ok: facts ? have.some((value) => value >= req.java!) : undefined, hint: have.some((value) => value >= req.java!) ? undefined : translate("marketTypes.oneClickInstall") });
  }
  return rows;
}

export function appUrl(address: string | undefined, port: string | undefined, path = "") {
  if (!address || !port) return "";
  const first = port.split(/[ ,，]/)[0];
  return /^\d+$/.test(first) ? `http://${address}:${first}${path}` : "";
}
