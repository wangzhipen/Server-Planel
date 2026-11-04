#!/usr/bin/env node

/**
 * Browser REAL Acceptance for the disposable V1.1 lab.
 *
 * This runner deliberately uses a fresh Playwright context, reads credentials
 * only from environment variables, and never logs credential values, cookies,
 * headers, or page storage values. It uses an installed system browser when
 * available so the acceptance job does not download a second browser.
 */
import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repo = fileURLToPath(new URL("../../", import.meta.url));
const temporary = path.join(repo, "build", "tmp", "browser");
await fs.mkdir(temporary, { recursive: true });
for (const key of ["TEMP", "TMP", "TMPDIR"]) process.env[key] = temporary;
const { chromium } = require(require.resolve("playwright", { paths: [path.join(repo, "frontend")] }));

const args = process.argv.slice(2);
function arg(name, fallback = "") {
  const index = args.indexOf(name);
  return index >= 0 && args[index + 1] ? args[index + 1] : fallback;
}

const configuredBaseURL = arg("--base-url", process.env.PANEL_ACCEPTANCE_BASE_URL || "").replace(/\/$/, "");
let baseURL = configuredBaseURL;
try {
  const parsed = new URL(configuredBaseURL);
  if (!/^https?:$/.test(parsed.protocol)) throw new Error("unsupported protocol");
  baseURL = parsed.toString().replace(/\/$/, "");
} catch {
  baseURL = "";
}
const outputDir = path.resolve(arg("--output", path.join(repo, "build", "browser-acceptance")));
const appBasePath = (process.env.PANEL_ACCEPTANCE_APP_BASE_PATH || "/app").replace(/\/$/, "");
const expectedManifestPath = process.env.PANEL_ACCEPTANCE_RELEASE_MANIFEST || "";
const acceptanceAgentHostId = process.env.PANEL_ACCEPTANCE_AGENT_HOST_ID || "host-7c863366-a9c8-49f2-95a8-d8b6dabb8a16";
const username = process.env.SP_ACCEPT_WEB01_USER || "";
const password = process.env.SP_ACCEPT_WEB01_PASSWORD || "";
const results = [];
const artifacts = [];
const startedAt = new Date().toISOString();

function record(testId, status, evidence, errorCode = "") {
  results.push({ testId, status, evidence, errorCode, startedAt, finishedAt: new Date().toISOString() });
}

function browserPath() {
  const configured = process.env.PANEL_ACCEPTANCE_BROWSER_PATH;
  if (configured) return configured;
  const candidates = process.platform === "win32"
    ? [
        "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
        "C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe",
        "C:\\Program Files\\Microsoft\\Edge\\Application\\msedge.exe",
        "C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe",
      ]
    : ["/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"];
  return candidates.find((candidate) => {
    try { return require("node:fs").existsSync(candidate); } catch { return false; }
  }) || "";
}

function route(pathname) {
  return `${baseURL}${pathname.startsWith("/") ? pathname : `/${pathname}`}`;
}

async function redactPage(page) {
  await page.evaluate(() => {
    for (const input of document.querySelectorAll('input, textarea')) {
      if (input instanceof HTMLInputElement && input.type === "password") input.value = "";
      input.setAttribute("value", "[redacted]");
    }
    for (const node of document.querySelectorAll("[data-secret], [data-sensitive]")) node.textContent = "[redacted]";
  }).catch(() => {});
}

async function screenshotOnFailure(page, name) {
  try {
    await redactPage(page);
    const file = path.join(outputDir, "screenshots", `${name}.png`);
    await fs.mkdir(path.dirname(file), { recursive: true });
    await page.screenshot({ path: file, fullPage: false });
    artifacts.push(file);
  } catch { /* evidence is best effort and never changes the test result */ }
}

const expectedRoutes = [
  ["DASHBOARD", "/"], ["HOST_LIST", "/hosts"], ["HOST_WORKSPACE", "/hosts"],
  ["MONITORING", "/monitor"], ["TASKS", "/tasks"], ["AUDIT", "/audit"],
  ["SETTINGS", "/settings/general"], ["SOFTWARE", "/software"],
  ["DOCKER", "/docker"], ["COMPOSE", "/compose"], ["WEBSITES", "/websites"],
  ["DATABASE", "/database"], ["BACKUP", "/backups"], ["APPLICATIONS", "/apps"],
  ["NOTIFICATIONS", "/notifications"], ["TERMINAL", "/terminal"], ["FILES", "/files"],
  ["SERVICES", "/services"], ["PROCESSES", "/processes"], ["PORTS", "/ports"],
  ["NETWORK", "/network"],
];

let browser;
let context;
let page;
const oldApiRequests = [];
const serverErrors = [];
const notFoundResponses = [];
const consoleErrors = [];

try {
  if (!baseURL) {
    record("BROWSER_LAUNCH", "ENV_LIMITATION", "PANEL_ACCEPTANCE_BASE_URL is not set and no runtime-derived URL was available.", "PANEL_URL_MISSING");
  } else {
    let executablePath = browserPath();
    try {
      browser = await chromium.launch({ headless: true, ...(executablePath ? { executablePath } : {}),
        ...(process.env.PANEL_ACCEPTANCE_NO_PROXY === "1" ? { args: ["--no-proxy-server"] } : {}) });
      record("BROWSER_LAUNCH", "PASS_REAL", `Playwright Chromium launched using ${executablePath || "managed browser"}.`);
    } catch (error) {
      record("BROWSER_LAUNCH", "ENV_LIMITATION", "Playwright or a usable system browser could not be launched.", "BROWSER_LAUNCH_FAILED");
    }
    if (browser) {
      context = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
      page = await context.newPage();
      page.on("console", (message) => { if (message.type() === "error") consoleErrors.push(message.text().slice(0, 240)); });
      page.on("pageerror", (error) => consoleErrors.push(String(error).slice(0, 240)));
      page.on("response", (response) => {
        const url = response.url();
        if (/\/api\/(?:v4|v6|v7|legacy)(?:\/|$)/i.test(url)) oldApiRequests.push(url.replace(/\?.*$/, ""));
        if (response.status() >= 500) serverErrors.push(`${response.status()} ${url.replace(/\?.*$/, "")}`);
        if (response.status() === 404) notFoundResponses.push(url.replace(/\?.*$/, ""));
      });
      let rootResponse;
      try {
        rootResponse = await page.goto(route("/"), { waitUntil: "domcontentloaded", timeout: 20000 });
        if (rootResponse && rootResponse.status() < 500) record("BROWSER_PANEL_OPEN", "PASS_REAL", `Panel opened at configured acceptance URL; HTTP ${rootResponse.status()}.`);
        else record("BROWSER_PANEL_OPEN", "FAIL", "Panel returned a server error while opening the configured acceptance URL.", "PANEL_OPEN_5XX");
      } catch (error) {
        record("BROWSER_PANEL_OPEN", "FAIL", "Configured acceptance Panel URL could not be opened: " + String(error?.message || error).split("\n")[0], "PANEL_OPEN_FAILED");
      }

      let loggedIn = false;
      try {
        let passwordField = page.locator('input[type="password"]').first();
        let loginFormVisible = await passwordField.isVisible().catch(() => false);
        // Some deployments serve the unauthenticated form at the Panel root.
        // Only request the configured login path when the root did not expose
        // a form, keeping the browser evidence tied to the real base URL.
        if (!loginFormVisible) {
          await page.goto(route(process.env.PANEL_ACCEPTANCE_LOGIN_PATH || "/login"), { waitUntil: "domcontentloaded", timeout: 15000 }).catch(() => {});
          passwordField = page.locator('input[type="password"]').first();
          loginFormVisible = await passwordField.isVisible().catch(() => false);
        }
        if (!loginFormVisible) {
          record("BROWSER_LOGIN", "FAIL", "The configured Panel did not expose a login form at /login; a fresh authenticated session was not proven.", "LOGIN_FORM_MISSING");
        } else if (!username || !password) {
          record("BROWSER_LOGIN", "ENV_LIMITATION", "Login form is present but SP_ACCEPT_WEB01_USER/PASSWORD were not supplied; values were not requested or recorded.", "CREDENTIAL_MISSING");
        } else {
          const userField = page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first();
          await userField.fill(username);
          await passwordField.fill(password);
          await page.getByRole("button", { name: /^(sign in|log in|login|登录|登陆)$/i }).click();
          await page.waitForURL((url) => url.pathname === appBasePath || url.pathname.startsWith(appBasePath + "/"), { timeout: 15000 }).catch(() => {});
          const loginPath = new URL(page.url()).pathname;
          loggedIn = (loginPath === appBasePath || loginPath.startsWith(appBasePath + "/")) && !(await page.locator('input[type="password"]').first().isVisible().catch(() => false));
          if (!loggedIn) await screenshotOnFailure(page, "login-failed");
          record("BROWSER_LOGIN", loggedIn ? "PASS_REAL" : "FAIL", loggedIn ? "Fresh authenticated browser session established." : "Login submission did not leave the login form.", loggedIn ? "" : "LOGIN_REJECTED");
        }
      } catch (error) {
        record("BROWSER_LOGIN", "FAIL", "Login page or submit interaction failed.", "LOGIN_INTERACTION_FAILED");
      }

      if (loggedIn) {
        try {
          const runtimeResponse = await page.evaluate(async () => {
            const response = await fetch("/api/v8/runtime", { credentials: "include", cache: "no-store" });
            return { status: response.status, body: await response.json().catch(() => ({})) };
          });
          const runtime = runtimeResponse.body;
          const manifest = expectedManifestPath
            ? JSON.parse(await fs.readFile(path.resolve(expectedManifestPath), "utf8"))
            : null;
          const identity = {
            version: runtime?.version,
            commit: runtime?.commit,
            frontendHash: runtime?.frontendHash,
            contractHash: runtime?.apiContractHash,
            featureManifestHash: runtime?.featureManifestHash,
            schemaVersion: runtime?.schemaVersion,
            agentProtocol: runtime?.agentProtocolVersion,
          };
          const fields = Object.keys(identity);
          const mismatches = manifest ? fields.filter((field) => String(identity[field] ?? "") !== String(manifest[field] ?? "")) : fields;
          record("RUNTIME_IDENTITY", runtimeResponse.status === 200 && manifest && mismatches.length === 0 ? "PASS_REAL" : "FAIL",
            runtimeResponse.status === 200 && manifest && mismatches.length === 0
              ? `Authenticated runtime identity matches ${manifest.version}/${manifest.commit} and its release manifest.`
              : `Runtime identity did not match the release manifest; HTTP ${runtimeResponse.status}; mismatches=${mismatches.join(",") || "manifest missing"}.`,
            runtimeResponse.status === 200 && manifest && mismatches.length === 0 ? "" : "RUNTIME_IDENTITY_MISMATCH");
        } catch {
          record("RUNTIME_IDENTITY", "FAIL", "Authenticated runtime identity could not be compared with the release manifest.", "RUNTIME_IDENTITY_CHECK_FAILED");
        }
        for (const [id, pathname] of expectedRoutes) {
          try {
            const response = await page.goto(route(`${appBasePath}${pathname}`), { waitUntil: "domcontentloaded", timeout: 15000 });
            await page.waitForFunction(() => Boolean(document.querySelector('[data-active-pane="true"], main')?.textContent?.trim()), null, { timeout: 15000 });
            const bodyText = (await page.locator("body").innerText().catch(() => "")).trim();
            const usable = Boolean(response && response.status() >= 200 && response.status() < 400 && !new URL(page.url()).pathname.startsWith("/login") && bodyText.length > 0);
            record(id, usable ? "PASS_REAL" : "FAIL", usable ? `Real route rendered with HTTP ${response.status()}.` : "Route returned no usable DOM or a server error.", usable ? "" : "ROUTE_NOT_USABLE");
          } catch (error) {
            record(id, "FAIL", "Real route navigation failed.", "ROUTE_NAVIGATION_FAILED");
            await screenshotOnFailure(page, id.toLowerCase());
          }
        }
        try {
          const monitorResponse = await page.goto(route(`${appBasePath}/hosts/${encodeURIComponent(acceptanceAgentHostId)}/monitor`), { waitUntil: "domcontentloaded", timeout: 15000 });
          await page.getByRole("button", { name: /^(实时|Realtime|Live)$/i }).click();
          const qualityPattern = /数据\s*：\s*(实时|已过期|已降级|暂无)|data\s*:\s*(available|stale|degraded|none)|^(实时采集中|数据延迟|采集失败|暂无监控数据|Live|Delayed|Collection failed|No monitoring data yet)/i;
          await page.getByText(qualityPattern).first().waitFor({ state: "visible", timeout: 10000 });
          const stateVisible = await page.getByText(qualityPattern).first().isVisible();
          const monitorStatus = monitorResponse?.status() ?? 0;
          record("MONITORING_AGENT_STATE", monitorStatus >= 200 && monitorStatus < 500 && stateVisible ? "PASS_REAL" : "FAIL",
            `HTTP ${monitorStatus || "no response"}; ${stateVisible ? "explicit realtime/stale/degraded/no-data state rendered." : "no explicit data-quality state rendered."}`,
            stateVisible ? "" : "MONITORING_QUALITY_NOT_VISIBLE");
        } catch {
          await screenshotOnFailure(page, "monitoring-state");
          record("MONITORING_AGENT_STATE", "FAIL", "The current Agent host monitoring state could not be verified in the browser.", "MONITORING_QUALITY_NOT_VISIBLE");
        }

        // The launcher is icon-only in the compact UI and its localized
        // aria-label may not contain the Latin word "assistant".  Match the
        // stable title/aria-label marker before falling back to visible text.
        let aiButton = page.locator('button[aria-label*="AI"], button[title*="AI"], button[data-testid*="ai" i]').first();
        if (!(await aiButton.isVisible().catch(() => false))) {
          aiButton = page.locator('button').filter({ hasText: /AI助手|AI 助手|AI assistant|assistant/i }).first();
        }
        if (await aiButton.isVisible().catch(() => false)) {
          const before = page.url();
          const existingAI = page.locator('[role="dialog"][aria-label*="AI"]').first();
          if (!(await existingAI.isVisible().catch(() => false))) await aiButton.click();
          // React mounts the global overlay on the next render tick. Wait for
          // the semantic dialog instead of sampling immediately; otherwise a
          // healthy click is reported as a false negative on slower hosts.
          const dialog = page.locator('[role="dialog"][aria-label*="AI"], [role="dialog"]').first();
          const opened = await dialog.waitFor({ state: "visible", timeout: 3000 }).then(() => true).catch(() => false);
          if (opened) {
            const box = await dialog.boundingBox();
            if (box) {
              await page.mouse.move(box.x + 20, box.y + 20);
              await page.mouse.down();
              await page.mouse.move(box.x + 45, box.y + 35);
              await page.mouse.up();
            }
          }
          record("AI_UI", opened && page.url() === before ? "PASS_REAL" : "FAIL", opened ? "AI floating assistant opened in place and remained on the current route." : "AI floating assistant was not rendered after the real click.", opened ? "" : "AI_UI_NOT_OPEN");
          if (opened) {
            // Close the overlay before testing the header menu; the floating
            // window intentionally sits above page content and would
            // otherwise intercept the logout link in a real browser.
            const closeAI = dialog.locator('button[aria-label*="关闭"], button[aria-label*="close" i]').first();
            await closeAI.click().catch(() => {});
            await page.waitForTimeout(100);
          }
        } else {
          record("AI_UI", "FAIL", "AI floating assistant launcher was not found on the real page.", "AI_LAUNCHER_MISSING");
        }

        const storage = await page.evaluate(() => ({
          local: Object.keys(localStorage), session: Object.keys(sessionStorage), cookies: document.cookie.split(";").map((item) => item.trim().split("=")[0]).filter(Boolean),
        })).catch(() => ({ local: [], session: [], cookies: [] }));
        const sensitive = [...storage.local, ...storage.session, ...storage.cookies].filter((key) => /password|secret|api[_-]?key|private|credential|token|authorization/i.test(key));
        record("BROWSER_SECURITY", sensitive.length === 0 ? "PASS_REAL" : "FAIL", sensitive.length === 0 ? "Browser storage and cookie names contain no sensitive credential keys." : "Sensitive credential-like storage keys were found.", sensitive.length === 0 ? "" : "SENSITIVE_BROWSER_STORAGE");

        for (const viewport of [[1920, 1080], [1366, 768], [1280, 720], [768, 900]]) {
          await page.setViewportSize({ width: viewport[0], height: viewport[1] });
          const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 2).catch(() => false);
          if (overflow) {
            record("RESPONSIVE", "FAIL", `Horizontal overflow at ${viewport[0]}x${viewport[1]}.`, "RESPONSIVE_OVERFLOW");
            break;
          }
          if (viewport[0] === 768) record("RESPONSIVE", "PASS_REAL", "Navigation and content stayed within the viewport matrix (1920/1366/1280/768).", "");
        }

        let logout = page.locator('button, a[href="/logout"]').filter({ hasText: /logout|退出登录|退出/i }).first();
        if (!(await logout.isVisible().catch(() => false))) {
          const userMenu = page.locator('button[aria-label*="用户"], button[aria-label*="user" i]').first();
          if (await userMenu.isVisible().catch(() => false)) {
            await userMenu.click();
            logout = page.locator('button, a[href="/logout"], [role="menuitem"]').filter({ hasText: /logout|退出登录|退出/i }).first();
          }
        }
        if (await logout.isVisible().catch(() => false)) {
          await logout.click();
          await page.waitForURL((url) => url.pathname.startsWith("/login"), { timeout: 15000 }).catch(() => {});
          const loggedOut = await page.locator('input[type="password"]').first().isVisible().catch(() => false);
          record("BROWSER_LOGOUT", loggedOut ? "PASS_REAL" : "FAIL", loggedOut ? "Session logout returned to the login form." : "Logout did not return to the login state.", loggedOut ? "" : "LOGOUT_NOT_CONFIRMED");
        } else {
          record("BROWSER_LOGOUT", "ENV_LIMITATION", "No logout control was exposed by the authenticated route.", "LOGOUT_CONTROL_MISSING");
        }
      } else {
        record("BROWSER_LOGOUT", "ENV_LIMITATION", "Fresh login was not proven, so logout was not attempted.", "LOGIN_NOT_PROVEN");
        for (const [id] of [["BROWSER_DASHBOARD"], ["DASHBOARD"], ["HOST_LIST"], ["HOST_WORKSPACE"], ["MONITORING"], ["TERMINAL"], ["FILES"], ["DOCKER"], ["SOFTWARE"], ["TASKS"], ["AUDIT"], ["SETTINGS"], ["AI_UI"], ["HOST_SWITCH"], ["NO_DATA"], ["RESPONSIVE"]]) {
          record(id, "ENV_LIMITATION", "Fresh login was not proven, so authenticated business-page interaction was not attempted.", "LOGIN_NOT_PROVEN");
        }
      }
      if (oldApiRequests.length) record("BROWSER_V8_ONLY", "FAIL", "Browser requested a retired API namespace: " + oldApiRequests[0], "RETIRED_API_REQUEST");
      else record("BROWSER_V8_ONLY", "PASS_REAL", "Observed browser requests did not include /api/v4, /api/v6, /api/v7, or /api/legacy.", "");
      const unexpected404 = notFoundResponses.filter((url) => !/\/favicon(?:\.ico)?$/i.test(url));
      if (serverErrors.length) record("BROWSER_NETWORK_ERRORS", "FAIL", "Unexpected HTTP 5xx observed: " + serverErrors[0], "NETWORK_5XX");
      else if (unexpected404.length) record("BROWSER_NETWORK_ERRORS", "FAIL", "Unexpected HTTP 404 observed: " + unexpected404[0], "NETWORK_404");
      else if (consoleErrors.length) record("BROWSER_CONSOLE_ERRORS", "FAIL", "Unexpected browser console/page errors observed: " + consoleErrors[0], "CONSOLE_ERROR");
      else record("BROWSER_CONSOLE_ERRORS", "PASS_REAL", "No unexpected console, page, or HTTP 5xx errors observed on the exercised path.", "");
    }
  }
} finally {
  await context?.close().catch(() => {});
  await browser?.close().catch(() => {});
}

await fs.mkdir(outputDir, { recursive: true });
const summary = {
  startedAt,
  finishedAt: new Date().toISOString(),
  baseURL: baseURL ? new URL(baseURL).origin : "",
  browser: browserPath() ? path.basename(browserPath()) : "managed",
  credentialsRecorded: false,
  artifacts,
  results,
};
await fs.writeFile(path.join(outputDir, "summary.json"), JSON.stringify(summary, null, 2), "utf8");
console.log(JSON.stringify(summary));
if (results.some((result) => result.status === "FAIL")) process.exitCode = 1;
else if (results.some((result) => result.status === "ENV_LIMITATION")) process.exitCode = 2;
