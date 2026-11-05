import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: ".", testMatch: "module-repair.pw.mjs", workers: 1, retries: 0, timeout: 30000,
  reporter: [["list"], ["json", { outputFile: "../../../build/module-repair/browser-regressions.json" }]],
  outputDir: "../../../build/module-repair/browser-artifacts",
  use: { browserName: "chromium", channel: "chrome", baseURL: "http://127.0.0.1:5191", headless: true },
  webServer: { command: "npm run dev -- --host 127.0.0.1 --port 5191 --strictPort", url: "http://127.0.0.1:5191/test-fixtures/module-repair.html", reuseExistingServer: false, timeout: 60000 },
});
