#!/usr/bin/env node

/**
 * Browser smoke test run by CI (scripts/pg-smoke.sh with BROWSER_ACCEPTANCE=1)
 * against the real panel on a fresh PostgreSQL database.
 *
 * It signs in through the real sign-in page, opens the main pages at desktop
 * width and at phone width (390 px), and fails when a page throws, shows the
 * route error card, sends the browser back to the sign-in page, or (on the
 * phone) is wider than the screen. It also checks that the web app manifest
 * and its icons load, so the panel can be added to a phone's home screen.
 *
 *   PANEL_BASE_URL=http://127.0.0.1:18084 PANEL_USER=... PANEL_PASSWORD=... \
 *     node acceptance/browser/ci-smoke.mjs --output build/browser-ci
 *
 * The password is read from the environment and never printed. A screenshot
 * of every page is kept in the output directory.
 */
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repo = fileURLToPath(new URL("../../", import.meta.url));
const { chromium } = require(require.resolve("playwright", { paths: [path.join(repo, "frontend")] }));

const args = process.argv.slice(2);
const outputIndex = args.indexOf("--output");
const output = path.resolve(outputIndex >= 0 ? args[outputIndex + 1] : path.join(repo, "build", "browser-ci"));
fs.mkdirSync(output, { recursive: true });

const base = (process.env.PANEL_BASE_URL || "").replace(/\/$/, "");
const username = process.env.PANEL_USER || "";
const password = process.env.PANEL_PASSWORD || "";
if (!base || !username || !password) {
  console.error("set PANEL_BASE_URL, PANEL_USER and PANEL_PASSWORD");
  process.exit(2);
}

// Pages every fresh panel can show without a host.
const pages = [
  "/app/",
  "/app/hosts",
  "/app/notifications",
  "/app/tasks",
  "/app/backups",
  "/app/alerts",
  "/app/users",
  "/app/audit",
  "/app/accounts",
  "/app/settings/general",
  "/app/settings/appearance",
];

function browserPath() {
  if (process.env.PANEL_ACCEPTANCE_BROWSER_PATH) return process.env.PANEL_ACCEPTANCE_BROWSER_PATH;
  for (const candidate of ["/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/chromium-browser"]) {
    if (fs.existsSync(candidate)) return candidate;
  }
  return undefined; // Playwright's own Chromium (npx playwright install chromium)
}

const failures = [];
const fail = (where, message) => {
  failures.push(`${where}: ${message}`);
  console.log(`FAIL ${where}: ${message}`);
};

function slug(pathname, label) {
  return `${label}-${pathname.replace(/^\/app\/?/, "").replace(/[^a-z0-9]+/gi, "-") || "home"}.png`;
}

async function visit(context, label, pathname, { phone }) {
  const page = await context.newPage();
  const thrown = [];
  page.on("pageerror", (error) => thrown.push(String(error && error.message ? error.message : error).slice(0, 300)));
  const where = `${label} ${pathname}`;
  try {
    const response = await page.goto(base + pathname, { waitUntil: "domcontentloaded", timeout: 30000 });
    if (!response || response.status() >= 400) {
      fail(where, `HTTP ${response ? response.status() : "no response"}`);
      return;
    }
    await page.waitForLoadState("networkidle", { timeout: 15000 }).catch(() => {});
    // Lazy pages show a loading line first; give them a moment to settle.
    await page.waitForTimeout(800);
    const url = new URL(page.url());
    if (url.pathname.startsWith("/login")) {
      fail(where, "sent back to the sign-in page");
      return;
    }
    const shell = phone ? "mobile-shell" : "workbench-shell";
    if (!(await page.getByTestId(shell).first().isVisible().catch(() => false))) fail(where, `the ${shell} is not shown`);
    if (await page.getByTestId("route-error").first().isVisible().catch(() => false)) fail(where, "the page shows its error card");
    const text = (await page.locator("body").innerText().catch(() => "")).trim();
    if (!text) fail(where, "the page is blank");
    if (phone) {
      const width = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth }));
      if (width.scroll > width.client + 1) fail(where, `wider than the screen (${width.scroll}px in ${width.client}px)`);
    }
    for (const message of thrown) fail(where, `uncaught error: ${message}`);
  } catch (error) {
    fail(where, String(error && error.message ? error.message : error).split("\n")[0]);
  } finally {
    await page.screenshot({ path: path.join(output, slug(pathname, label)), fullPage: false }).catch(() => {});
    await page.close().catch(() => {});
  }
  if (!failures.some((line) => line.startsWith(where))) console.log(`ok   ${where}`);
}

const executablePath = browserPath();
const browser = await chromium.launch({ headless: true, executablePath, args: ["--no-sandbox"] });
try {
  // Sign in through the real sign-in page.
  const desktop = await browser.newContext({ viewport: { width: 1366, height: 900 }, locale: "zh-CN" });
  const login = await desktop.newPage();
  await login.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 30000 });
  await login.locator("#username").fill(username);
  await login.locator("#password").fill(password);
  await Promise.all([
    login.waitForURL((url) => url.pathname.startsWith("/app"), { timeout: 30000 }).catch(() => {}),
    login.locator("#login-submit").click(),
  ]);
  if (!new URL(login.url()).pathname.startsWith("/app")) {
    await login.screenshot({ path: path.join(output, "sign-in.png") }).catch(() => {});
    console.error("sign-in through the browser failed");
    process.exit(1);
  }
  console.log("ok   signed in through the sign-in page");

  // The web app manifest and its icons, for "add to home screen".
  const manifestHref = await login.locator('link[rel="manifest"]').getAttribute("href").catch(() => null);
  if (!manifestHref) {
    fail("pwa", "the app page has no manifest link");
  } else {
    const manifestURL = new URL(manifestHref, login.url());
    const response = await desktop.request.get(manifestURL.toString());
    if (!response.ok()) {
      fail("pwa", `manifest HTTP ${response.status()}`);
    } else {
      const manifest = await response.json().catch(() => null);
      if (!manifest || !manifest.name || !manifest.start_url || !Array.isArray(manifest.icons) || manifest.icons.length === 0) {
        fail("pwa", "the manifest is missing its name, start_url or icons");
      } else {
        for (const icon of manifest.icons) {
          const iconResponse = await desktop.request.get(new URL(icon.src, manifestURL).toString());
          const type = iconResponse.headers()["content-type"] || "";
          if (!iconResponse.ok() || !type.startsWith("image/")) fail("pwa", `icon ${icon.src}: HTTP ${iconResponse.status()} ${type}`);
        }
        if (!failures.some((line) => line.startsWith("pwa"))) console.log(`ok   pwa manifest and ${manifest.icons.length} icons`);
      }
    }
  }
  await login.close();

  for (const pathname of pages) await visit(desktop, "desktop", pathname, { phone: false });

  const phone = await browser.newContext({
    viewport: { width: 390, height: 844 },
    deviceScaleFactor: 3,
    isMobile: true,
    hasTouch: true,
    locale: "zh-CN",
    storageState: await desktop.storageState(),
  });
  for (const pathname of pages) await visit(phone, "phone", pathname, { phone: true });
  await phone.close();
  await desktop.close();
} finally {
  await browser.close();
}

console.log(`browser smoke: ${pages.length * 2} page visits, ${failures.length} failed; screenshots in ${path.relative(repo, output) || output}`);
process.exit(failures.length ? 1 : 0);
