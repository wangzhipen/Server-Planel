import { test, expect } from "@playwright/test";
import { budgetViolations } from "../../scripts/performance-budget.mjs";

// Actual browser rendering and HTTP transport, with isolated fixture data.
// Budgets are deliberately broad absolute ceilings, never fixture constants
// substituted for measured values. They apply to this local lab, not an SLA.
for (const count of [10, 100, 500]) {
  test(`real hosts page ${count} records and cancellation`, async ({ page }, testInfo) => {
    const widths = { 10: 390, 100: 768, 500: 1440 };
    await page.setViewportSize({ width: widths[count], height: 900 });
    const requests = [], aborted = [], unexpected = [], errors = [];
    let releaseSlow;
    let failHostRefresh = false;
    page.on("console", (message) => { if (message.type() === "error") console.error(message.text()); });
    page.on("response", (response) => { if (response.status() >= 400) console.error(response.status(), response.url()); });
    page.on("pageerror", (error) => { errors.push(error.message); console.error(error.message); });
    page.on("request", (request) => {
      if (new URL(request.url()).pathname.startsWith("/api/")) requests.push(new URL(request.url()).pathname);
    });
    page.on("requestfailed", (request) => {
      if (new URL(request.url()).pathname.startsWith("/api/")) aborted.push(new URL(request.url()).pathname);
    });
    const hosts = Array.from({ length: count }, (_, i) => ({ id: `perf-${i}`, name: `PERF HOST ${i}`, address: `192.0.2.${i % 250 + 1}`, connectionMode: "agent", enabled: true, status: "offline" }));
    await page.route("**/api/**", async (route) => {
      const path = new URL(route.request().url()).pathname;
      if (!path.startsWith("/api/")) return route.continue();
      if (path === "/api/v8/hosts" && failHostRefresh) return route.fulfill({ status: 503, json: { success: false, message: "fixture temporarily unavailable" } });
      let body;
      if (path === "/api/v8/hosts") body = { success: true, hosts };
      else if (path === "/api/v8/session") body = { success: true, user: { id: "perf", role: "readonly" } };
      else if (path === "/api/v8/credentials") body = { success: true, credentials: [] };
      else if (path === "/api/v8/host-groups") body = { success: true, groups: [], tags: [], hosts: [] };
      else if (path === "/api/v8/alert-center/silences") body = { success: true, silences: [] };
      else if (/\/capabilities$/.test(path)) body = { success: true, agent: { status: "offline", capabilities: [] }, capabilities: [], system: {} };
      else if (/^\/api\/performance\/(slow|fast)$/.test(path)) {
        if (path.endsWith("slow")) await new Promise((r) => { releaseSlow = r; });
        body = { identity: path.split("/").at(-1) };
      } else { unexpected.push(path); body = { success: true }; }
      await route.fulfill({ json: body }).catch((error) => {
        if (!route.request().failure()) throw error;
      });
    });
    const started = performance.now();
    await page.goto("/tests/browser/performance.html");
    await expect(page.locator("#root")).toBeAttached();
    await expect(page.getByText(`PERF HOST ${count - 1}`, { exact: true }).first()).toBeVisible({ timeout: 15000 });
    const readyMs = performance.now() - started;
    await page.getByRole("button", { name: "Switch query identity" }).click();
    await expect(page.locator('output[data-query="fast"]')).toHaveText(["fast", "fast"]);
    expect(releaseSlow).toBeDefined();
    releaseSlow();
    // Let the deliberately late answer arrive. It must not overwrite fast.
    await expect.poll(() => aborted.filter((p) => p === "/api/performance/slow").length).toBe(1);
    await page.waitForTimeout(1000);
    await expect(page.locator('output[data-query="fast"]')).toHaveText(["fast", "fast"]);
    const metrics = await page.evaluate(() => ({ ...window.panelPerformance, heapBytes: performance.memory?.usedJSHeapSize ?? null }));
    const result = { source: "real-browser-isolated-api", hosts: count, width: widths[count], requests: requests.length, readyMs, aborted: aborted.length, ...metrics };
    await testInfo.attach(`metrics-${count}`, { body: JSON.stringify(result, null, 2), contentType: "application/json" });
    console.log(JSON.stringify(result));
    expect(errors).toEqual([]);
    expect(unexpected).toEqual([]);
    expect(requests.filter((p) => p === "/api/v8/hosts")).toHaveLength(1);
    expect(requests.filter((p) => /\/capabilities$/.test(p)).length).toBeLessThanOrEqual(1);
    expect(requests.filter((p) => p === "/api/performance/slow")).toHaveLength(1);
    expect(requests.filter((p) => p === "/api/performance/fast")).toHaveLength(1);
    expect(budgetViolations(result)).toEqual([]);
    expect(metrics.commits).toBeGreaterThan(0);
    // U01: failed same-session background refresh must preserve the already
    // rendered host list at mobile/tablet/desktop widths and show the error.
    failHostRefresh = true;
    await page.getByRole("button", { name: /^(刷新主机|Refresh hosts)$/i }).click();
    await expect(page.getByRole("alert")).toBeVisible();
    await expect(page.locator("[data-host-record]")).toHaveCount(count);
    await testInfo.attach(`hosts-${widths[count]}-failed-refresh`, { body: await page.screenshot(), contentType: "image/png" });
  });
}
