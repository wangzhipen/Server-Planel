import { settleHealth, type HealthStreak } from "@/desktop/health-streak";

export type HostChange = { id: string; online: boolean };

/**
 * Hosts whose connection really changed since the last reading. One odd reading
 * changes nothing, a host seen for the first time is not news, and states other
 * than online and offline (disabled, checking) are not readings at all.
 */
export function hostChanges(streaks: Map<string, HealthStreak>, statuses: Record<string, string>): HostChange[] {
  const changes: HostChange[] = [];
  for (const [id, status] of Object.entries(statuses)) {
    if (status !== "online" && status !== "offline") continue;
    const before = streaks.get(id) ?? { shown: true, known: false, against: 0 };
    const after = settleHealth(before, status === "online");
    streaks.set(id, after);
    if (before.known && before.shown !== after.shown) changes.push({ id, online: after.shown });
  }
  return changes;
}
