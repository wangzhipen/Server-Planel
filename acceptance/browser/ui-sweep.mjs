#!/usr/bin/env node

/**
 * Page-by-page UI sweep: signs in through the real sign-in page and opens
 * every page of the web app, the settings sections and each host module of
 * the first host, at phone width (390 px) and desktop width (1440 px).
 *
 * For each visit it records what a person would notice and what the browser
 * console shows:
 *   - the page throws, logs a console error, or an API call answers 5xx
 *     (4xx answers are listed too, but only as information);
 *   - the page is blank, shows its error card or sends the browser back to
 *     the sign-in page;
 *   - the page is wider than the screen, and which elements stick out past
 *     the right edge (elements inside a box that scrolls sideways are fine);
 *   - a fixed bar (the phone's bottom navigation) covers a button or a field.
 * A full-page screenshot of every visit is kept, with report.json and
 * report.md next to them.
 *
 *   PANEL_BASE_URL=http://127.0.0.1:18084 PANEL_USER=... PANEL_PASSWORD=... \
 *     node acceptance/browser/ui-sweep.mjs --output build/ui-sweep [--strict]
 *
 * Without --strict it always exits 0 once it has signed in, so the report and
 * screenshots are kept even when pages have problems; with --strict any
 * problem fails the run. The password is never printed.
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
const option = (name) => { const index = args.indexOf(name); return index >= 0 ? args[index + 1] : undefined; };
const output = path.resolve(option("--output") || path.join(repo, "build", "ui-sweep"));
const strict = args.includes("--strict");
// --deep: on every page also open each tab (and the tabs it reveals) and each
// "new / add" dialog, and report what goes wrong after each click.
const deep = args.includes("--deep");
const pageBudgetMs = Number(option("--page-budget") || 45000);
fs.mkdirSync(output, { recursive: true });

const base = (process.env.PANEL_BASE_URL || "").replace(/\/$/, "");
const username = process.env.PANEL_USER || "";
const password = process.env.PANEL_PASSWORD || "";
if (!base || !username || !password) {
  console.error("set PANEL_BASE_URL, PANEL_USER and PANEL_PASSWORD");
  process.exit(2);
}

// Every top-level page (frontend/src/app/routes.ts) and the pages reached
// from them that have their own address.
const globalPages = [
  "/", "/hosts", "/agent-guide", "/search", "/notifications", "/alerts", "/tasks", "/monitor",
  "/terminal", "/files", "/ide", "/transfers", "/services", "/accounts", "/processes", "/ports",
  "/software", "/cron", "/network", "/storage", "/penetration", "/docker", "/compose", "/websites",
  "/database", "/backups", "/deployments", "/apps", "/k8s", "/vmlab", "/plugins", "/ai",
  "/remote-desktop", "/diagnostic", "/mcp", "/security", "/probe", "/audit", "/users", "/setup",
];
const settingsSections = [
  "general", "account", "system", "appearance", "terminal", "runtime", "agent", "ai", "members",
  "credentials", "notifications", "security", "advanced", "about",
];
// frontend/src/pages/host-workspace/workspace-tabs.ts
const hostSections = [
  "overview", "monitoring", "terminal", "files", "services", "accounts", "processes", "cron", "ports",
  "network", "storage", "software", "docker", "compose", "websites", "database", "backups", "remote-desktop",
];

const viewports = {
  phone: { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true },
  desktop: { viewport: { width: 1440, height: 900 } },
};

function browserPath() {
  if (process.env.PANEL_ACCEPTANCE_BROWSER_PATH) return process.env.PANEL_ACCEPTANCE_BROWSER_PATH;
  for (const candidate of ["/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/chromium-browser"]) {
    if (fs.existsSync(candidate)) return candidate;
  }
  return undefined;
}

const slug = (label, pathname) => `${label}-${pathname.replace(/^\/app\/?/, "").replace(/host-[0-9a-f-]+/i, "host").replace(/[^a-z0-9]+/gi, "-").replace(/^-|-$/g, "") || "home"}.png`;

// Runs in the page: controls that a fixed bar along the bottom of the screen
// (the phone navigation) sits on top of. Call it after scrolling every
// scrolling box to its end: a control still covered then can never be
// reached. Hidden controls (the phone hides the AI launcher) are skipped.
function coveredByBars() {
  const width = document.documentElement.clientWidth;
  const shown = (element) => {
    for (let node = element; node && node !== document.body; node = node.parentElement) {
      const style = getComputedStyle(node);
      if (style.display === "none" || style.visibility === "hidden" || style.opacity === "0" || style.pointerEvents === "none") return false;
    }
    return true;
  };
  const bars = [...document.body.querySelectorAll("*")].filter((element) => {
    const style = getComputedStyle(element);
    if (style.position !== "fixed" || !shown(element)) return false;
    const box = element.getBoundingClientRect();
    return box.bottom >= innerHeight - 2 && box.height > 0 && box.height < innerHeight / 3 && box.width > width / 2;
  });
  const covered = [];
  if (!bars.length) return covered;
  for (const control of document.body.querySelectorAll("button, a[href], input, select, textarea, [role=button]")) {
    if (bars.some((bar) => bar.contains(control)) || !shown(control)) continue;
    const box = control.getBoundingClientRect();
    if (box.width === 0 || box.height === 0 || box.bottom <= 0 || box.top >= innerHeight) continue;
    const x = box.left + box.width / 2;
    const y = box.top + box.height / 2;
    if (x < 0 || x > width || y < 0 || y > innerHeight) continue;
    const top = document.elementFromPoint(x, y);
    if (top && !control.contains(top) && bars.some((bar) => bar.contains(top))) {
      const text = (control.innerText || control.getAttribute("aria-label") || control.getAttribute("placeholder") || "").trim().replace(/\s+/g, " ").slice(0, 40);
      covered.push(`${control.tagName.toLowerCase()}${control.getAttribute("data-testid") ? `[data-testid=${control.getAttribute("data-testid")}]` : ""} "${text}"`);
    }
  }
  return covered.slice(0, 6);
}

// Scrolls the page and every box that scrolls up and down to its end.
function scrollToEnd() {
  window.scrollTo(0, document.documentElement.scrollHeight);
  for (const element of document.body.querySelectorAll("*")) {
    const style = getComputedStyle(element);
    if (["auto", "scroll"].includes(style.overflowY) && element.scrollHeight > element.clientHeight + 4) element.scrollTop = element.scrollHeight;
  }
}

// Runs in the page: elements that stick out past the right edge of the
// screen, ignoring those inside a box that clips or scrolls sideways.
function measureLayout() {
  const width = document.documentElement.clientWidth;
  const result = { scrollWidth: document.documentElement.scrollWidth, clientWidth: width, sticking: [] };
  const describe = (element) => {
    const id = element.id ? `#${element.id}` : "";
    const testId = element.getAttribute("data-testid") ? `[data-testid=${element.getAttribute("data-testid")}]` : "";
    const cls = typeof element.className === "string" ? element.className.split(/\s+/).filter(Boolean).slice(0, 4).map((c) => `.${c}`).join("") : "";
    const text = (element.innerText || element.getAttribute("aria-label") || "").trim().replace(/\s+/g, " ").slice(0, 40);
    return `${element.tagName.toLowerCase()}${id}${testId}${cls}${text ? ` "${text}"` : ""}`;
  };
  const clipped = (element) => {
    for (let node = element.parentElement; node && node !== document.body; node = node.parentElement) {
      const style = getComputedStyle(node);
      if (["auto", "scroll", "hidden", "clip"].includes(style.overflowX)) {
        const box = node.getBoundingClientRect();
        if (box.right <= width + 1) return true;
      }
    }
    return false;
  };
  for (const element of document.body.querySelectorAll("*")) {
    const style = getComputedStyle(element);
    if (style.display === "none" || style.visibility === "hidden" || style.position === "fixed") continue;
    const box = element.getBoundingClientRect();
    if (box.width === 0 || box.height === 0) continue;
    if (box.right > width + 1 && !clipped(element)) {
      // Report the outermost offender only.
      if (!result.sticking.some((entry) => entry.element.contains(element))) result.sticking.push({ element, right: Math.round(box.right) });
    }
  }
  result.sticking = result.sticking.slice(0, 6).map((entry) => `${describe(entry.element)} right=${entry.right}`);
  return result;
}


// Visible tab controls inside the page's main area: TabBar tabs and the
// underlined module tabs (a nav of buttons).
function tabLocator(page) {
  return page.locator('main [role="tab"]:visible, main nav[aria-label] > button:visible');
}

async function settle(page) {
  await page.waitForLoadState("networkidle", { timeout: 3000 }).catch(() => {});
  await page.waitForTimeout(500);
}

// What went wrong since the last mark: errors thrown, 5xx answers, a GET that
// found no such address, the error card, an empty main area.
// The runner has no Prometheus, so monitoring history is off there, and the
// panel answers "history unavailable" (503) as it should. That answer is a
// state, not a fault; a page that keeps asking after it is one.
const HISTORY_OFF = /^503 GET \/api\/v8\/monitoring\/[a-z/]+: .*MONITORING_UNAVAILABLE/;
function judgeAnswers(lines, problems, notes, where = "") {
  const prefix = where ? `${where}: ` : "";
  const historyOff = lines.filter((line) => HISTORY_OFF.test(line)).length;
  if (historyOff > 3) problems.push(`${prefix}asked for monitoring history ${historyOff} times after it was reported off`);
  for (const line of new Set(lines)) {
    const bad = (line.startsWith("5") && !HISTORY_OFF.test(line)) || /^40[45] GET /.test(line);
    (bad ? problems : notes).push(`${prefix}api ${line}`);
  }
}

async function checkAfter(page, record, seen, where) {
  const errors = seen.thrown.splice(seen.thrownMark);
  const answers = seen.apiAnswers.slice(seen.apiMark);
  seen.apiMark = seen.apiAnswers.length;
  for (const message of errors) record.problems.push(`${where}: uncaught error: ${message}`);
  judgeAnswers(answers, record.problems, [], where);
  if (await page.getByTestId("route-error").first().isVisible().catch(() => false)) record.problems.push(`${where}: the page shows its error card`);
  const text = (await page.locator("main:visible").first().innerText().catch(() => "") || await page.locator("body").innerText().catch(() => "")).trim();
  if (!text) record.problems.push(`${where}: the page is blank`);
  seen.thrownMark = seen.thrown.length;
}

const openerPattern = /^\+?\s*(新建|添加|创建|新增)/;

async function openDialogs(page, record, seen, where, started) {
  const buttons = page.locator("main button:visible");
  const count = Math.min(await buttons.count().catch(() => 0), 80);
  const labels = [];
  for (let index = 0; index < count; index += 1) {
    const text = ((await buttons.nth(index).innerText().catch(() => "")) || "").trim().replace(/\s+/g, " ");
    if (openerPattern.test(text) && !labels.includes(text) && !(await buttons.nth(index).isDisabled().catch(() => true))) labels.push(text);
  }
  for (const text of labels.slice(0, 3)) {
    if (Date.now() - started > pageBudgetMs) return;
    const button = page.locator("main button:visible", { hasText: text }).first();
    try {
      await button.click({ timeout: 3000 });
      await page.waitForTimeout(700);
      await settle(page);
      const dialog = page.locator('[role="dialog"]:visible, [role="alertdialog"]:visible').first();
      const opened = await dialog.isVisible().catch(() => false);
      record.opened = (record.opened || 0) + (opened ? 1 : 0);
      if (opened) {
        const box = await dialog.boundingBox().catch(() => null);
        const vw = page.viewportSize()?.width || 0;
        if (box && vw && (box.x < -1 || box.x + box.width > vw + 1)) record.problems.push(`${where} › ${text}: the dialog is wider than the screen`);
      }
      await checkAfter(page, record, seen, `${where} › ${text}`);
      await page.keyboard.press("Escape").catch(() => {});
      await page.waitForTimeout(300);
      if (await dialog.isVisible().catch(() => false)) await page.keyboard.press("Escape").catch(() => {});
    } catch (error) {
      record.notes.push(`${where} › ${text}: ${String(error.message || error).split("\n")[0].slice(0, 120)}`);
    }
  }
}

async function explore(page, record, captured) {
  const started = Date.now();
  const seen = { thrown: captured.thrown, apiAnswers: captured.apiAnswers, thrownMark: captured.thrown.length, apiMark: captured.apiAnswers.length };
  const clicked = new Set();
  record.tabs = [];
  if (captured.label === "desktop") await openDialogs(page, record, seen, "page", started);
  // Breadth first over the tabs on the page, then the tabs each one reveals.
  for (let round = 0; round < 3; round += 1) {
    const tabs = tabLocator(page);
    const count = Math.min(await tabs.count().catch(() => 0), 30);
    const fresh = [];
    for (let index = 0; index < count; index += 1) {
      const text = ((await tabs.nth(index).innerText().catch(() => "")) || "").trim().replace(/\s+/g, " ").slice(0, 30);
      if (text && !clicked.has(text) && !fresh.includes(text)) fresh.push(text);
    }
    if (!fresh.length) break;
    for (const text of fresh) {
      if (Date.now() - started > pageBudgetMs) { record.notes.push(`time budget reached after ${record.tabs.length} tabs`); return; }
      clicked.add(text);
      const tab = tabLocator(page).filter({ hasText: text }).first();
      if (!(await tab.isVisible().catch(() => false))) continue;
      try {
        await tab.click({ timeout: 3000 });
        await settle(page);
        record.tabs.push(text);
        await checkAfter(page, record, seen, `tab ${text}`);
        if (captured.label === "phone") {
          const layout = await page.evaluate(measureLayout);
          if (layout.scrollWidth > layout.clientWidth + 1) record.problems.push(`tab ${text}: wider than the screen (${layout.scrollWidth}px)`);
        } else {
          await openDialogs(page, record, seen, `tab ${text}`, started);
        }
      } catch (error) {
        record.notes.push(`tab ${text}: ${String(error.message || error).split("\n")[0].slice(0, 120)}`);
      }
    }
  }
}

const visits = [];

async function visit(context, label, pathname) {
  const page = await context.newPage();
  const record = { label, path: pathname, problems: [], notes: [], screenshot: slug(label, pathname) };
  const thrown = [];
  const consoleErrors = [];
  const apiAnswers = [];
  page.on("pageerror", (error) => thrown.push(String(error && error.message ? error.message : error).slice(0, 300)));
  page.on("console", (message) => { if (message.type() === "error") consoleErrors.push(message.text().slice(0, 300)); });
  page.on("response", async (response) => {
    const url = new URL(response.url());
    if (!url.pathname.startsWith("/api/") || response.status() < 400) return;
    let line = `${response.status()} ${response.request().method()} ${url.pathname}`;
    // Name the action of a POST (only that field, never the whole body).
    try { const action = JSON.parse(response.request().postData() || "{}").action; if (typeof action === "string") line += ` (${action.slice(0, 40)})`; } catch { /* not JSON */ }
    if (response.status() >= 500) line += `: ${(await response.text().catch(() => "")).replace(/\s+/g, " ").slice(0, 200)}`;
    apiAnswers.push(line);
  });
  try {
    const response = await page.goto(base + "/app" + pathname.replace(/^\/app/, ""), { waitUntil: "domcontentloaded", timeout: 30000 });
    if (!response || response.status() >= 400) record.problems.push(`HTTP ${response ? response.status() : "no response"}`);
    // Pages that stream (events, terminals) never go quiet; wait a little only.
    await page.waitForLoadState("networkidle", { timeout: 5000 }).catch(() => {});
    await page.waitForTimeout(800);
    if (new URL(page.url()).pathname.startsWith("/login")) record.problems.push("sent back to the sign-in page");
    record.finalPath = new URL(page.url()).pathname;
    if (await page.getByTestId("route-error").first().isVisible().catch(() => false)) record.problems.push("the page shows its error card");
    const text = (await page.locator("main:visible").first().innerText().catch(() => "") || await page.locator("body").innerText().catch(() => "")).trim();
    if (!text) record.problems.push("the page is blank");
    record.heading = (await page.locator("h1, h2").first().innerText().catch(() => "")).trim().slice(0, 60);
    const layout = await page.evaluate(measureLayout);
    if (layout.scrollWidth > layout.clientWidth + 1) record.problems.push(`wider than the screen (${layout.scrollWidth}px in ${layout.clientWidth}px)`);
    for (const line of layout.sticking) record.problems.push(`sticks out past the right edge: ${line}`);
    await page.screenshot({ path: path.join(output, record.screenshot), fullPage: true }).catch(() => {});
    if (label === "phone") {
      await page.evaluate(scrollToEnd);
      await page.waitForTimeout(400);
      for (const line of await page.evaluate(coveredByBars)) record.problems.push(`covered by a fixed bar at the end of the page: ${line}`);
      await page.screenshot({ path: path.join(output, record.screenshot.replace(/\.png$/, "-end.png")) }).catch(() => {});
    }
    for (const message of consoleErrors) record.notes.push(`console error: ${message}`);
    const loadAnswers = apiAnswers.length;
    for (const message of thrown.splice(0)) record.problems.push(`uncaught error: ${message}`);
    if (deep) await explore(page, record, { thrown, apiAnswers, label });
    judgeAnswers(apiAnswers.slice(0, loadAnswers), record.problems, record.notes);
  } catch (error) {
    record.problems.push(String(error && error.message ? error.message : error).split("\n")[0]);
  } finally {
    if (!fs.existsSync(path.join(output, record.screenshot))) await page.screenshot({ path: path.join(output, record.screenshot) }).catch(() => {});
    await page.close().catch(() => {});
  }
  visits.push(record);
  console.log(`${record.problems.length ? "FAIL" : "ok  "} ${label} ${pathname}${record.tabs ? ` [${record.tabs.length} tabs, ${record.opened || 0} dialogs]` : ""}${record.problems.length ? `\n       ${record.problems.join("\n       ")}` : ""}`);
}

const browser = await chromium.launch({ headless: true, executablePath: browserPath(), args: ["--no-sandbox"] });
try {
  const desktop = await browser.newContext({ ...viewports.desktop, locale: "zh-CN" });
  const login = await desktop.newPage();
  await login.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 30000 });
  // The sign-in page itself, at both widths.
  await login.screenshot({ path: path.join(output, "desktop-login.png"), fullPage: true }).catch(() => {});
  await login.locator("#username").fill(username);
  await login.locator("#password").fill(password);
  await Promise.all([
    login.waitForURL((url) => url.pathname.startsWith("/app"), { timeout: 30000 }).catch(() => {}),
    login.locator("#login-submit").click(),
  ]);
  if (!new URL(login.url()).pathname.startsWith("/app")) {
    await login.screenshot({ path: path.join(output, "sign-in-failed.png") }).catch(() => {});
    console.error("sign-in through the browser failed");
    process.exit(1);
  }
  // A new account gets the welcome tour over the first page; keep one
  // screenshot of it, then mark it seen so it does not cover every page.
  await login.waitForTimeout(1500);
  await login.screenshot({ path: path.join(output, "desktop-welcome-tour.png") }).catch(() => {});
  await login.evaluate(() => fetch("/api/v8/account/guide", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ tourDone: true, done: ["tour"] }) })).catch(() => {});
  const hostsAnswer = await desktop.request.get(`${base}/api/v8/hosts`);
  const hostList = hostsAnswer.ok() ? (await hostsAnswer.json()).hosts || [] : [];
  const hostId = hostList[0]?.id;
  await login.close();

  const pages = [
    ...globalPages,
    ...settingsSections.map((section) => `/settings/${section}`),
    ...(hostId ? hostSections.map((section) => `/hosts/${encodeURIComponent(hostId)}/${section}`) : []),
  ];
  if (!hostId) console.log("note: no host, so the host module pages were left out");

  const phoneLogin = await browser.newContext({ ...viewports.phone, locale: "zh-CN" });
  const phoneLoginPage = await phoneLogin.newPage();
  await phoneLoginPage.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 30000 }).catch(() => {});
  await phoneLoginPage.waitForTimeout(800);
  await phoneLoginPage.screenshot({ path: path.join(output, "phone-login.png"), fullPage: true }).catch(() => {});
  await phoneLogin.close();

  for (const pathname of pages) await visit(desktop, "desktop", pathname);
  const phone = await browser.newContext({ ...viewports.phone, locale: "zh-CN", storageState: await desktop.storageState() });
  for (const pathname of pages) await visit(phone, "phone", pathname);
  await phone.close();
  await desktop.close();
} finally {
  await browser.close();
}

const failing = visits.filter((entry) => entry.problems.length);
fs.writeFileSync(path.join(output, "report.json"), JSON.stringify({ base, visits }, null, 2));
const lines = [
  "# UI sweep", "",
  `${visits.length} visits, ${failing.length} with problems.`, "",
  "| width | page | heading | problems | notes | screenshot |", "|---|---|---|---|---|---|",
  ...visits.map((entry) => `| ${entry.label} | ${entry.path.replace(/host-[0-9a-f-]+/i, "{host}")} | ${(entry.heading || "").replace(/\|/g, "/")} | ${entry.problems.join("<br>").replace(/\|/g, "/") || "-"} | ${entry.notes.join("<br>").replace(/\|/g, "/") || "-"} | ${entry.screenshot} |`),
];
fs.writeFileSync(path.join(output, "report.md"), lines.join("\n") + "\n");
console.log(`ui sweep: ${visits.length} visits, ${failing.length} with problems; report in ${path.relative(repo, output) || output}`);
process.exit(strict && failing.length ? 1 : 0);
