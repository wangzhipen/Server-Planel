import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";

const calls: string[] = [];
let savedTasks: unknown[] = [];
vi.mock("@/api/v8", () => ({
  v8Api: {
    listBackupPolicies: async () => ({ policies: [{ id: "p1", name: "web daily", source: { hostId: "h1" } }, { id: "p2", name: "other", source: { hostId: "h2" } }] }),
    listPortMappings: async () => ({ mappings: [{ id: "m1", name: "ssh", hostId: "h1" }] }),
    deleteBackupPolicy: async (id: string) => { calls.push(`backup ${id}`); },
    deletePortMapping: async (id: string) => { calls.push(`mapping ${id}`); throw new Error("gone"); },
    call: async (method: string, path: string, body?: { tasks: unknown[] }) => {
      if (path === "/api/v8/git-deploy/apps") throw new Error("not allowed");
      if (path === "/api/v8/ai/tasks" && method === "GET") return { tasks: [{ id: "t1", name: "check", hostId: "h1" }, { id: "t2", name: "keep", hostId: "h2" }] };
      if (path === "/api/v8/ai/tasks" && method === "PUT") { savedTasks = body?.tasks || []; return {}; }
      calls.push(`${method} ${path}`);
      return {};
    },
  },
}));

// Deleting a host left its backups, mappings and schedules behind, still
// pointing at a host that no longer exists (found in acceptance, r390).
describe("a host's linked settings", () => {
  it("lists only that host's items and skips a source it cannot read", async () => {
    const { listHostDependents } = await import("@/lib/host-dependents");
    expect(await listHostDependents("h1")).toEqual([
      { kind: "backup", id: "p1", name: "web daily" },
      { kind: "mapping", id: "m1", name: "ssh" },
      { kind: "aiTask", id: "t1", name: "check" },
    ]);
  });

  it("names the items it could not delete and keeps other hosts' tasks", async () => {
    const { listHostDependents, removeHostDependents } = await import("@/lib/host-dependents");
    const result = await removeHostDependents(await listHostDependents("h1"));
    expect(result.removed).toBe(2);
    expect(result.failed).toEqual([{ kind: "mapping", id: "m1", name: "ssh" }]);
    expect(savedTasks).toEqual([{ id: "t2", name: "keep", hostId: "h2" }]);
  });

  it("deletes them only after the host itself is deleted", () => {
    const dialog = readFileSync("src/pages/hosts/host-delete-dialog.tsx", "utf8");
    expect(dialog.indexOf("await onDelete(hostId)")).toBeLessThan(dialog.indexOf("await removeHostDependents("));
    expect(dialog).toContain("if (!(await onDelete(hostId))) return;");
  });
});
