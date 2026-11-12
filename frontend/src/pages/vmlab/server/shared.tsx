// What the server VM lab's views share: tasks, sizes and status.
import type { V8VMLabInstance } from "@/api/generated/v8";
import type { MachineStatus } from "@/components/vmlab/workspace";
import { cn } from "@/lib/utils";

// The panel server's own KVM lab, on the same list and detail as the lab on
// this computer. Machines run on the panel server through libvirt; every
// long step is a Task Center task.

export type ServerTask = { id: string; status: string; progress: number; sourceId?: string; name?: string; message?: string; errorMessage?: string; createdAt?: string };

export function record(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

export function taskOf(value: unknown): ServerTask | undefined {
  const item = record(value);
  if (typeof item.id !== "string" || typeof item.status !== "string") return undefined;
  const progress = Number(item.progress);
  return {
    id: item.id, status: item.status, progress: Number.isFinite(progress) ? Math.max(0, Math.min(100, progress)) : 0,
    sourceId: typeof item.sourceId === "string" ? item.sourceId : undefined, name: typeof item.name === "string" ? item.name : undefined,
    message: typeof item.message === "string" ? item.message : undefined, errorMessage: typeof item.errorMessage === "string" ? item.errorMessage : undefined,
    createdAt: typeof item.createdAt === "string" ? item.createdAt : undefined,
  };
}

export function requireSuccess<T extends { success?: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function gib(bytes: number) {
  if (!Number.isFinite(bytes) || bytes <= 0) return "—";
  const value = bytes / 1024 ** 3;
  return `${value.toFixed(value < 10 ? 1 : 0)} GiB`;
}

export const finished = ["success", "failed", "cancelled", "interrupted"];

export const running = (state: string) => state === "running" || state === "ready";

export function statusOf(item: V8VMLabInstance): MachineStatus {
  if (running(item.state)) return "running";
  if (item.state === "stopped") return "stopped";
  if (["reserved", "provisioning", "deleting"].includes(item.state)) return "busy";
  if (item.state === "retained") return "offline";
  return "error";
}

export function Meter({ label, value, percent, title }: { label: string; value: string; percent?: number; title?: string }) {
  const level = percent === undefined ? "" : percent >= 90 ? "bg-destructive" : percent >= 75 ? "bg-warning" : "bg-primary";
  return (
    <div className="min-w-0 space-y-1" title={title}>
      <div className="flex items-baseline justify-between gap-1 text-micro"><span className="text-muted-foreground">{label}</span><span className="num truncate font-medium">{value}</span></div>
      <div className="h-1 rounded-full bg-muted">{percent !== undefined && <div className={cn("h-1 rounded-full", level)} style={{ width: `${Math.max(2, Math.min(100, percent))}%` }} />}</div>
    </div>
  );
}
