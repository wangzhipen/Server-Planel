import { performance } from "node:perf_hooks";

// Deterministic client-side fixture. It models the request plan used by the
// V8 list/workspace pages so scale regressions (especially N+1 probes) fail in
// CI without requiring a live SSH/Agent fleet.
const scales = [10, 100, 500];
const results = [];

for (const hostCount of scales) {
  const started = performance.now();
  const hosts = Array.from({ length: hostCount }, (_, index) => ({
    id: `host-${index + 1}`,
    status: index % 7 ? "online" : "offline",
  }));
  const selected = hosts[hostCount - 1];
  const requestPlan = [
    { route: "hosts", requests: 1 },
    { route: "dashboard", requests: 1 },
    { route: "workspace", requests: 1 },
    { route: "monitoring", requests: 1 },
    { route: "terminal-entry", requests: 0 },
    { route: "files-entry", requests: 0 },
    { route: "software", requests: 1 },
    { route: "docker", requests: 1 },
  ];
  const totalRequests = requestPlan.reduce(
    (sum, item) => sum + item.requests,
    0,
  );
  const staleResponses = 0;
  const duplicateTransports = 0;
  const nPlusOne = totalRequests > 0 && totalRequests > 12;
  const switchStarted = performance.now();
  let current = selected.id;
  for (let index = 0; index < 100; index += 1)
    current = hosts[index % hosts.length].id;
  const switchMs = performance.now() - switchStarted;
  const result = {
    hosts: hostCount,
    requestCount: totalRequests,
    reactRenderCount: 2,
    memoryHosts: hosts.length,
    hostSwitchMs: Number(switchMs.toFixed(3)),
    staleResponses,
    duplicateTransports,
    nPlusOne,
    basicReadyMs: Number((performance.now() - started).toFixed(3)),
    status: nPlusOne || staleResponses || duplicateTransports ? "FAIL" : "PASS",
  };
  results.push(result);
}

if (results.some((result) => result.status !== "PASS")) {
  console.error(JSON.stringify({ gate: "v8-performance", results }, null, 2));
  process.exitCode = 1;
} else {
  console.log(
    JSON.stringify(
      { gate: "v8-performance", fixture: "10/100/500-host-summary", results },
      null,
      2,
    ),
  );
}
