// The host a page opens on when no host is chosen yet. It waits for the
// monitoring overview (shared with the shell, so usually cached) to know
// which hosts are online; without it the first host is used.
import { useMemo } from "react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { defaultHost } from "@/lib/host-availability";

type OverviewHosts = { overview?: { hosts?: { items?: Array<{ hostId?: string; status?: string }> } } };

export function useDefaultHost<T extends { id: string; enabled?: boolean }>(hosts: readonly T[] | undefined): T | undefined {
  const overview = useV8Query((signal) => v8Api.getMonitoringOverview({ signal }), [], { passSignal: true, dedupKey: "dashboard-monitoring-overview", cacheTtlMs: 15_000 });
  const statuses = useMemo(() => {
    const items = (overview.data as OverviewHosts | undefined)?.overview?.hosts?.items || [];
    return Object.fromEntries(items.filter((item) => item.hostId && item.status).map((item) => [item.hostId as string, String(item.status)]));
  }, [overview.data]);
  const waiting = !overview.data && !overview.error;
  return useMemo(() => (waiting ? undefined : defaultHost(hosts, statuses)), [hosts, statuses, waiting]);
}
