export const browserBudget = Object.freeze({ requests: 14, commits: 40, renderMs: 5000, readyMs: 15000, heapBytes: 256 * 1024 * 1024, staleCommits: 0 });
export function budgetViolations(metrics) {
  return Object.entries(browserBudget).filter(([key, limit]) =>
    typeof metrics[key] !== "number" || !Number.isFinite(metrics[key]) || metrics[key] < 0 || metrics[key] > limit,
  ).map(([key]) => key);
}
