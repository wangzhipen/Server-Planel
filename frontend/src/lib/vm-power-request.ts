export type PowerAction = "start" | "stop" | "restart";
type Pending = { operation: PowerAction; key: string; taskId?: string };
type Store = Pick<Storage, "getItem" | "setItem" | "removeItem">;

// Keep a recovery key across route changes and reloads. No credentials are stored.
export class VMPowerRequests {
  private pending = new Map<string, Pending>();
  constructor(private store?: Store) {}
  private id(actor: string, instance: string) { return `vmlab-power:${actor}:${instance}`; }
  private read(id: string): Pending | undefined {
    if (this.pending.has(id)) return this.pending.get(id);
    try {
      const value = JSON.parse(this.store?.getItem(id) || "null");
      if (value && ["start", "stop", "restart"].includes(value.operation) && typeof value.key === "string" && value.key) {
        this.pending.set(id, value); return value;
      }
    } catch { /* In-memory recovery still works if browser storage is unavailable. */ }
  }
  private write(id: string, value: Pending) {
    this.pending.set(id, value);
    try { this.store?.setItem(id, JSON.stringify(value)); } catch { /* Retain the in-memory key. */ }
  }
  recovery(actor: string, instance: string): Readonly<Pending> | undefined {
    return this.read(this.id(actor, instance));
  }
  begin(actor: string, instance: string, operation: PowerAction, createKey: () => string): string {
    const id = this.id(actor, instance), prior = this.read(id);
    if (prior && prior.operation !== operation) throw new Error("POWER_RESULT_PENDING");
    if (prior) return prior.key;
    const value = { operation, key: createKey() }; this.write(id, value); return value.key;
  }
  accepted(actor: string, instance: string, taskId: string) {
    const id = this.id(actor, instance), prior = this.read(id);
    if (prior) this.write(id, { ...prior, taskId });
  }
  settled(actor: string, task: { id: string; sourceId?: string; status: string }) {
    if (!["success", "failed", "cancelled", "interrupted"].includes(task.status)) return;
    const match = /^power:(start|stop|restart):(.+)$/.exec(task.sourceId || "");
    if (!match) return;
    const id = this.id(actor, match[2]), prior = this.read(id);
    if (!prior || prior.operation !== match[1] || prior.taskId !== task.id) return;
    this.pending.delete(id);
    try { this.store?.removeItem(id); } catch { /* The next accepted task remains authoritative. */ }
  }
}
