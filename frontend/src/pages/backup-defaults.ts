import { v8Api, type V8BackupPolicy, type V8BackupSource } from "@/api/v8";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

/** What a database that was just created is backed up with unless the box
 * is unticked (delivery plan 2.4): a daily dump, seven kept. */
export function databasePolicy(input: { hostId: string; engine: string; port: number; credentialId: string; database: string }, tx: Tx): V8BackupPolicy {
  const source: V8BackupSource = { id: `database-${input.hostId}-${input.engine}-${input.database}`, kind: "database", name: tx("数据库 {d}", "Database {d}", { d: input.database }), path: "", engine: input.engine, port: input.port, database: input.database, credentialId: input.credentialId, hostId: input.hostId, applicationInstanceId: "", includes: [], excludes: [] };
  return { id: "", name: tx("数据库 {d} 每日备份", "Database {d} daily backup", { d: input.database }), source, storageId: "local", schedule: "daily", cron: "", retentionCount: 7, maxAgeDays: 7, enabled: true } as V8BackupPolicy;
}

/** Deletes the scheduled backups of a database that was just deleted; their
 * archives stay. Returns how many were deleted. */
export async function removeDatabaseBackups(hostId: string, engine: string, database: string): Promise<number> {
  const policies = await v8Api.listBackupPolicies();
  const matching = (policies.policies || []).filter((item) => coversDatabase(item.source as V8BackupSource, hostId, engine, database));
  for (const policy of matching) await v8Api.deleteBackupPolicy(String(policy.id), { confirm: true });
  return matching.length;
}

/** Whether a policy already backs up this database on this host. */
export function coversDatabase(source: Partial<V8BackupSource> | undefined, hostId: string, engine: string, database: string): boolean {
  return source?.kind === "database" && source.hostId === hostId && source.engine === engine && source.database === database;
}

export async function ensureDatabaseBackup(input: { hostId: string; engine: string; port: number; credentialId: string; database: string }, tx: Tx): Promise<"created" | "exists"> {
  const policies = await v8Api.listBackupPolicies();
  if ((policies.policies || []).some((item) => coversDatabase(item.source as V8BackupSource, input.hostId, input.engine, input.database))) return "exists";
  await v8Api.createBackupPolicy(databasePolicy(input, tx));
  return "created";
}

/** A new host's system configuration backup (/etc daily, seven kept). An
 * Agent host has not said what it runs yet, so the policy is saved switched
 * off and its first report turns it on (Linux) or removes it (Windows). */
export function hostConfigPolicy(hostId: string, hostName: string, enabled: boolean, tx: Tx): V8BackupPolicy {
  const source: V8BackupSource = { id: `host-config-${hostId}`, kind: "files", name: tx("{h} 系统配置", "{h} system configuration", { h: hostName }), path: "/etc", engine: "", port: 0, database: "", credentialId: "", hostId, applicationInstanceId: "", includes: [], excludes: [] };
  return { id: "", name: enabled ? tx("{h} 系统配置每日备份", "{h} configuration daily backup", { h: hostName }) : tx("{h} 系统配置每日备份（主机上线后开启）", "{h} configuration daily backup (starts once the host is online)", { h: hostName }), source, storageId: "local", schedule: "daily", cron: "", retentionCount: 7, maxAgeDays: 7, enabled } as V8BackupPolicy;
}
