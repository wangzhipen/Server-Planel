import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: ".", testMatch: "*.pw.mjs", workers: 1, retries: 0,
  timeout: 45000,
  reporter: [["list"], ["json", { outputFile: "../../../build/performance/browser-tests.json" }]],
  outputDir: "../../../build/performance/browser-artifacts",
  use: { browserName: "chromium", channel: process.env.PANEL_PERFORMANCE_BROWSER_CHANNEL || (process.platform === "win32" ? "msedge" : undefined), baseURL: "http://127.0.0.1:5189", headless: true },
  webServer: { command: "npm run dev -- --host 127.0.0.1 --port 5189 --strictPort", url: "http://127.0.0.1:5189/tests/browser/performance.html", reuseExistingServer: false, timeout: 60000, env: { VITE_ASSET_BASE: "/" } },
});
