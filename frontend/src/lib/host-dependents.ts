// What still points at a host: scheduled backups, port mappings, AI
// scheduled tasks and Git deploy apps. Deleting the host left them behind,
// running against a host that no longer exists (found in acceptance, r390).
import { v8Api } from "@/api/v8";

export type HostDependentKind = "backup" | "mapping" | "aiTask" | "gitDeploy";
export type HostDependent = { kind: HostDependentKind; id: string; name: string };

type Row = Record<string, unknown>;
const text = (value: unknown) => (typeof value === "string" ? value : "");

/** listHostDependents reads every source; one that cannot be read (for
 * example a feature the reader may not use) is left out, not an error. */
export async function listHostDependents(hostId: string): Promise<HostDependent[]> {
  const sources: Array<Promise<HostDependent[]>> = [
    v8Api.listBackupPolicies().then((response) => ((response.policies || []) as unknown as Row[]).filter((item) => (item.source as Row | undefined)?.hostId === hostId).map((item) => ({ kind: "backup" as const, id: text(item.id), name: text(item.name) || text(item.id) }))),
    v8Api.listPortMappings().then((response) => ((response.mappings || []) as Row[]).filter((item) => item.hostId === hostId).map((item) => ({ kind: "mapping" as const, id: text(item.id), name: text(item.name) || text(item.id) }))),
    v8Api.call<{ tasks?: Row[] }>("GET", "/api/v8/ai/tasks").then((response) => (response.tasks || []).filter((item) => item.hostId === hostId).map((item) => ({ kind: "aiTask" as const, id: text(item.id), name: text(item.name) || text(item.id) }))),
    v8Api.call<{ apps?: Row[] }>("GET", "/api/v8/git-deploy/apps").then((response) => (response.apps || []).filter((item) => item.hostId === hostId).map((item) => ({ kind: "gitDeploy" as const, id: text(item.id), name: text(item.name) || text(item.id) }))),
  ];
  const results = await Promise.allSettled(sources);
  return results.flatMap((result) => (result.status === "fulfilled" ? result.value.filter((item) => item.id) : []));
}

/** removeHostDependents deletes the chosen items and names the ones that
 * could not be deleted, so the reader can remove them by hand. */
export async function removeHostDependents(items: readonly HostDependent[]): Promise<{ removed: number; failed: HostDependent[] }> {
  const failed: HostDependent[] = [];
  let removed = 0;
  const attempt = async (item: HostDependent, run: () => Promise<unknown>) => {
    try { await run(); removed++; } catch { failed.push(item); }
  };
  for (const item of items) {
    if (item.kind === "backup") await attempt(item, () => v8Api.deleteBackupPolicy(item.id, { confirm: true }));
    else if (item.kind === "mapping") await attempt(item, () => v8Api.deletePortMapping(item.id));
    else if (item.kind === "gitDeploy") await attempt(item, () => v8Api.call("DELETE", `/api/v8/git-deploy/apps/${encodeURIComponent(item.id)}`));
  }
  // AI scheduled tasks are saved as one list.
  const tasks = items.filter((item) => item.kind === "aiTask");
  if (tasks.length) {
    const drop = new Set(tasks.map((item) => item.id));
    try {
      const response = await v8Api.call<{ tasks?: Row[] }>("GET", "/api/v8/ai/tasks");
      await v8Api.call("PUT", "/api/v8/ai/tasks", { tasks: (response.tasks || []).filter((item) => !drop.has(text(item.id))) });
      removed += tasks.length;
    } catch {
      failed.push(...tasks);
    }
  }
  return { removed, failed };
}
