// What the control pages share: reading rows, task states and badges.


export type Row = Record<string, any>;

export function rows(value: unknown, key: string) {
  const data =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : {};
  return Array.isArray(data[key]) ? (data[key] as Row[]) : [];
}

export function value(row: Row, ...keys: string[]) {
  for (const key of keys)
    if (row[key] !== undefined && row[key] !== null && row[key] !== "")
      return typeof row[key] === "object"
        ? JSON.stringify(row[key])
        : String(row[key]);
  return "—";
}

export function variant(status: string) {
  return ["running", "active", "success", "completed", "enabled"].some((item) =>
    status.toLowerCase().includes(item),
  )
    ? ("success" as const)
    : ["failed", "error", "denied", "offline"].some((item) =>
          status.toLowerCase().includes(item),
        )
      ? ("danger" as const)
      : ("warning" as const);
}

export function taskIsActive(status: string) {
  const normalized = status.toLowerCase();
  return [
    "queued",
    "pending",
    "running",
    "cancelling",
    "starting",
    "transferring",
    "copying",
    "verifying",
  ].some((item) => normalized.includes(item));
}

export function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export function taskDetailView(
  selected: string,
  detailError?: unknown,
  logsError?: unknown,
) {
  if (!selected) return "select" as const;
  if (detailError || logsError) return "error" as const;
  return "content" as const;
}

export function Detail({ label, value: content }: { label: string; value: string }) {
  return (
    <div>
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 break-all font-medium">{content}</p>
    </div>
  );
}
