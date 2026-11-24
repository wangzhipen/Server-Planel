export interface InvalidationEvent { type: string; resource?: string; hostId?: string; taskId?: string }

// Progress updates invalidate lifecycle reads, not every resource on the host.
// Resource inventories are refreshed when the durable task settles.
export function runtimeEventInvalidatesKey(event: InvalidationEvent, key: string): boolean {
  const type=event.type.toLowerCase(), value=key.toLowerCase();
  const host=(event.hostId || "").toLowerCase();
  if (host && value.includes("host-") && !value.includes(host)) return false;
  const includes=(...families: string[])=>families.some((family)=>value.includes(family));
  // Kubernetes reads come from the cluster (live watches or their own
  // refresh), never from host events: "k8s-monitoring" must not reload on
  // every host metrics sample.
  if (value.includes("k8s-") && !type.startsWith("task.")) return false;
  if (type.startsWith("task.")) {
    if (includes("task")) return true;
    if (!["task.completed","task.failed","task.cancelled"].includes(type)) return false;
    const families: Record<string,string[]>= {docker:["docker","compose"],software:["software","capabilities","readiness"],transfer:["transfer","files"],backup:["backup","artifact"],deployment:["deployment","app"],vmlab:["vmlab","hosts","workspace"],operations:["operations","workspace","vmlab","hosts","services","process","port","network","database","website"],database:["database"]};
    return includes(...(families[event.resource || ""] || []),"dashboard");
  }
  // A sample changes readings. The chart catalog and the Prometheus state are not readings.
  if (type==="host.metrics_changed") return includes("monitor","metrics","dashboard") && !includes("monitoring-panels","monitoring-status");
  if (type.startsWith("host.")) return Boolean(host && value.includes(host)) || includes("hosts","workspace","dashboard");
  if (type.startsWith("software.")) return includes("software","catalog","compatibility");
  if (type.startsWith("application.")) return includes("app","dashboard");
  if (type.startsWith("deployment.")) return includes("deployment","task");
  if (type.startsWith("backup.") || type.startsWith("restore.")) return includes("backup","restore","task");
  if (type.startsWith("notification.")) return includes("notification");
  if (type.startsWith("alert.")) return includes("alert", "inbox", "dashboard");
  if (type.startsWith("ai.")) return includes("ai","conversation");
  return false;
}

// Metrics refreshes wait for one timer per host for that host's reads, and one
// timer for reads that cover every host: five hosts sampling must not refetch
// the fleet five times over.
export function metricsRefreshes(hostId: string): Array<{ timer: string; matches: (key: string) => boolean }> {
  const host = hostId.toLowerCase();
  const event = { type: "host.metrics_changed" };
  const refreshes = [{ timer: "fleet", matches: (key: string) => !key.toLowerCase().includes("host-") && runtimeEventInvalidatesKey(event, key) }];
  if (host) refreshes.push({ timer: host, matches: (key: string) => key.toLowerCase().includes(host) && runtimeEventInvalidatesKey(event, key) });
  return refreshes;
}
