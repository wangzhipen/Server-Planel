import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import path from "node:path";

const frontend = fileURLToPath(new URL("..", import.meta.url));
const repo = path.dirname(frontend);
function run(command, args, cwd, timeout, env = {}) {
  const result = spawnSync(command, args, { cwd, env: { ...process.env, ...env }, stdio: "inherit", timeout });
  if (result.error || result.status !== 0) {
    console.error("Performance gate failed", result.error?.message || `exit ${result.status}`);
    process.exit(1);
  }
}
// Synthetic and measured results remain separate. Missing browsers/counters
// fail rather than inventing a measurement or silently skipping the gate.
run(process.execPath, ["scripts/v8-performance-plan.mjs"], frontend, 10000);
run(process.execPath, ["--test", "scripts/performance-budget.check.mjs"], frontend, 10000);
run("go", ["test", "-p", "1", "./internal/api", "-run", "^TestHostListPerformanceGate$", "-count=1", "-v", "-timeout", "90s"], repo, 120000, { PANEL_PERFORMANCE_GATE: "1" });
run(process.execPath, ["node_modules/@playwright/test/cli.js", "test", "--config", "tests/performance/playwright.config.mjs"], frontend, 180000);
