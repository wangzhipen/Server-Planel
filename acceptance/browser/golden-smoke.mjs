#!/usr/bin/env node
/**
 * Golden-path Playwright browser E2E smoke test for Server Panel V8.
 *
 * Usage:
 *   PANEL_URL=https://127.0.0.1:8443 PANEL_USER=admin PANEL_PASS=... \
 *     node acceptance/browser/golden-smoke.mjs
 */
import { chromium } from "playwright";

const base = (process.env.PANEL_URL || "http://127.0.0.1:3000").replace(/\/+$/, "");
const username = process.env.PANEL_USER || "admin";
const password = process.env.PANEL_PASS || "";

if (!password) {
  console.error("PANEL_PASS is required");
  process.exit(2);
}

const browser = await chromium.launch({ headless: true });
const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } });
const page = await context.newPage();

const pageErrors = [];
const serverErrors = [];
page.on("pageerror", (err) => pageErrors.push(err.message));
page.on("response", (res) => {
  if (res.status() >= 500 && res.url().includes("/api/v8/")) {
    serverErrors.push(`${res.status()} ${res.url()}`);
  }
});

try {
  // 1. Login
  await page.goto(`${base}/app/login`, { waitUntil: "networkidle" });
  await page.fill('input[name="username"], input[autocomplete="username"]', username);
  await page.fill('input[type="password"]', password);
  await page.click('button[type="submit"]');
  await page.waitForURL(/\/app\/(dashboard|hosts|$)/, { timeout: 15000 });

  // 2. Navigate core pages and verify zero crashes / 5xx
  const routes = ["/app/dashboard", "/app/hosts", "/app/monitoring", "/app/notifications", "/app/ai", "/app/audit"];
  for (const route of routes) {
    await page.goto(`${base}${route}`, { waitUntil: "networkidle", timeout: 20000 });
    const bodyText = await page.locator("body").innerText();
    if (!bodyText || bodyText.trim().length < 20) {
      throw new Error(`Blank render detected on ${route}`);
    }
  }

  if (pageErrors.length > 0 || serverErrors.length > 0) {
    throw new Error(`E2E errors: pageErrors=${JSON.stringify(pageErrors)} serverErrors=${JSON.stringify(serverErrors)}`);
  }
  console.log(`GOLDEN SMOKE PASS: ${routes.length} routes verified on ${base}`);
} finally {
  await browser.close();
}
