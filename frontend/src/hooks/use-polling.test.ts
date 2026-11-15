import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import { startPolling } from "@/hooks/use-polling";

// Compose and container logs showed the last 100 lines once; following
// re-reads them every 3 seconds (r391 optimisation 10).
describe("following logs", () => {
  it("ticks on an interval, never overlaps a slow tick and stops", async () => {
    vi.useFakeTimers();
    try {
      let calls = 0;
      let release: () => void = () => undefined;
      const stop = startPolling(() => { calls++; return new Promise<void>((done) => { release = done; }); }, 3000);
      await vi.advanceTimersByTimeAsync(3000);
      expect(calls).toBe(1);
      await vi.advanceTimersByTimeAsync(9000);
      expect(calls).toBe(1);
      release();
      await vi.advanceTimersByTimeAsync(3000);
      expect(calls).toBe(2);
      stop();
      release();
      await vi.advanceTimersByTimeAsync(30000);
      expect(calls).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("is offered for Compose and container logs, and stops when the project changes", () => {
    const compose = readFileSync("src/pages/compose-page.tsx", "utf8");
    expect(compose).toContain('usePolling(() => run("project_logs", false, true)');
    expect(compose).toContain("useEffect(() => setFollowing(false), [activeHostId, projectName, composeFile]);");
    const dialogs = readFileSync("src/pages/docker/docker-dialogs.tsx", "utf8");
    expect(dialogs).toContain("usePolling(() => logs.reload(), following && Boolean(logsContainer));");
  });
});
