// Applying the AI's wizard fields (plan I9) to each wizard's own draft. Only
// fields the wizard has are taken, choices must be among the wizard's own,
// and passwords are never set: the user types them.
import type { WizardFields } from "@/components/ai-entry/wizard-assist";

const text = (value: unknown) => (typeof value === "string" && value.trim() ? value.trim() : undefined);
const number = (value: unknown) => (typeof value === "number" && Number.isFinite(value) ? value : undefined);
const flag = (value: unknown) => (typeof value === "boolean" ? value : undefined);

export function fillSite<T extends { domain: string; mode: string; root: string; rootTouched: boolean; proxy: string; port: string; backup: boolean }>(draft: T, fields: WizardFields, modes: readonly string[], rootBase: string): T {
  const next = { ...draft };
  const domain = text(fields.domain);
  if (domain) next.domain = domain;
  const mode = text(fields.mode);
  if (mode && modes.includes(mode)) next.mode = mode;
  const root = text(fields.root);
  if (root) Object.assign(next, { root, rootTouched: true });
  else if (domain && !next.rootTouched) next.root = `${rootBase}${domain}`;
  const proxy = text(fields.proxy);
  if (proxy) next.proxy = proxy;
  const port = number(fields.port);
  if (port) next.port = String(port);
  const backup = flag(fields.backup);
  if (backup !== undefined) next.backup = backup;
  return next;
}

export function fillDatabase<T extends { name: string; user: { name: string; password: string; permission: string }; backup: boolean }>(draft: T, fields: WizardFields, permissions: readonly string[]): T {
  const name = text(fields.name);
  const user = text(fields.user);
  const permission = text(fields.permission);
  const backup = flag(fields.backup);
  return {
    ...draft,
    name: name ?? draft.name,
    user: { ...draft.user, name: user ?? draft.user.name, permission: permission && permissions.includes(permission) ? permission : draft.user.permission },
    backup: backup ?? draft.backup,
  };
}

export type VMFill = { name?: string; count?: number; imageId?: string; cpus?: number; memoryMb?: number; diskGb?: number; username?: string; labNetwork?: boolean; start?: boolean; script?: string };

export function fillVM(fields: WizardFields, images: readonly string[], limits: { cpus: number; memoryMb: number }): VMFill {
  const out: VMFill = {};
  const name = text(fields.name);
  if (name) out.name = name;
  const count = number(fields.count);
  if (count) out.count = Math.min(10, Math.max(1, count));
  const image = text(fields.image);
  if (image && images.includes(image)) out.imageId = image;
  const cpus = number(fields.cpus);
  if (cpus) out.cpus = Math.min(cpus, limits.cpus);
  const memory = number(fields.memoryMb);
  if (memory) out.memoryMb = Math.min(memory, limits.memoryMb);
  const disk = number(fields.diskGb);
  if (disk) out.diskGb = disk;
  const username = text(fields.username);
  if (username) out.username = username;
  for (const key of ["labNetwork", "start"] as const) {
    const value = flag(fields[key]);
    if (value !== undefined) out[key] = value;
  }
  const script = text(fields.script);
  if (script) out.script = script;
  return out;
}

export function fillDeploy<T extends { name: string; repo: string; branch: string; dir: string; build: string; deploy: string; healthUrl: string; healthSeconds: number; keep: number }>(draft: T, fields: WizardFields, editing: boolean): T {
  const next = { ...draft };
  for (const key of ["repo", "branch", "dir", "build", "deploy", "healthUrl"] as const) {
    const value = text(fields[key]);
    if (value) next[key] = value;
  }
  // An app's name is fixed once it exists.
  const name = text(fields.name);
  if (name && !editing) next.name = name;
  const seconds = number(fields.healthSeconds);
  if (seconds) next.healthSeconds = seconds;
  const keep = number(fields.keep);
  if (keep) next.keep = keep;
  return next;
}
