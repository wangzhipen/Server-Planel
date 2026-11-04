// Real terminal acceptance: a fresh shell, numeric input, transport and display.
// Credentials are environment-only; this script never runs the typed digits.
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
import path from "node:path";
import fs from "node:fs/promises";

const repo = fileURLToPath(new URL("../../", import.meta.url));
const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.join(repo, "frontend")] }));
const base = new URL(process.env.PANEL_ACCEPTANCE_BASE_URL || "");
if (!["http:", "https:"].includes(base.protocol) || base.username || base.password) throw Error("Use an HTTP(S) panel URL without credentials");
const hostId = process.env.PANEL_ACCEPTANCE_AGENT_HOST_ID || "";
const username = process.env.SP_ACCEPT_WEB01_USER || "";
const password = process.env.SP_ACCEPT_WEB01_PASSWORD || "";
if (!/^host-[a-f0-9-]+$/.test(hostId) || !username || !password) throw Error("Panel host and acceptance account are required");
const output = path.resolve(repo, process.env.PANEL_TERMINAL_ACCEPTANCE_OUTPUT || "build/terminal-echo");
const relative = path.relative(repo, output);
if (relative === ".." || relative.startsWith(".." + path.sep) || path.isAbsolute(relative)) throw Error("Acceptance output must stay in the project directory");
await fs.mkdir(output, { recursive: true });
const temporary = path.join(repo, "build", "tmp", "browser");
await fs.mkdir(temporary, { recursive: true });
for (const key of ["TEMP", "TMP", "TMPDIR"]) process.env[key] = temporary;
const executablePath = process.env.PANEL_ACCEPTANCE_BROWSER_PATH || (process.platform === "win32" ? "C:/Program Files/Google/Chrome/Application/chrome.exe" : "");
const browser = await chromium.launch({ headless: true, ...(executablePath ? { executablePath } : {}), ...(process.env.PANEL_ACCEPTANCE_NO_PROXY === "1" ? { args: ["--no-proxy-server"] } : {}) });
const context = await browser.newContext({ viewport: { width: 1440, height: 950 } });
const page = await context.newPage();
const inputs = [], outputs = [];
const modules = [];
page.on("requestfinished", (request) => {
  const url = new URL(request.url());
  if (url.pathname.endsWith(".js")) modules.push({ path: url.pathname, responseEndMs: request.timing().responseEnd });
});
let opened = false;
page.on("websocket", (socket) => {
  if (!new URL(socket.url()).pathname.endsWith("/ws/v8/terminal")) return;
  socket.on("framereceived", (event) => {
    try {
      const frame = JSON.parse(event.payload);
      if (frame.type === "opened") opened = true;
      if (frame.type === "data" && typeof frame.payload === "string") outputs.push(frame.payload);
      if (frame.type === "output" && typeof frame.data === "string") outputs.push(frame.data);
    } catch { /* binary and control frames carry no terminal text */ }
  });
  socket.on("framesent", (event) => {
    try { const f = JSON.parse(event.payload); if (f.type === "input" && typeof f.data === "string" && /^\d+$/.test(f.data)) inputs.push(f.data); } catch { /* non-input frame */ }
  });
});
try {
  await page.goto(new URL("/login", base).href, { waitUntil: "domcontentloaded" });
  await page.locator('input[name="username"]').fill(username);
  await page.locator('input[type="password"]').fill(password);
  await page.getByRole("button", { name: /^(登录|Sign in|Log in|Login)$/i }).click();
  await page.waitForURL("**/app/**", { waitUntil: "domcontentloaded" });
  const runtime = await page.evaluate(async () => (await fetch("/api/v8/runtime")).json());
  await page.goto(new URL(`/app/hosts/${encodeURIComponent(hostId)}/terminal`, base).href, { waitUntil: "domcontentloaded" });
  const loadingStarted = Date.now();
  await page.locator(".xterm-helper-textarea").first().waitFor({ state: "attached", timeout: 60000 });
  const deadline = Date.now() + 20000;
  while (!opened && Date.now() < deadline) await new Promise((resolve) => setTimeout(resolve, 100));
  if (!opened) throw Error("The fresh terminal did not open");
  const digits = "1234567890";
  await page.locator(".xterm-helper-textarea").first().focus();
  await page.keyboard.type(digits, { delay: 100 });
  await page.waitForTimeout(700);
  const text = await page.locator(".xterm-screen").first().innerText();
  const raw = outputs.join("").replace(/\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07]*(?:\x07|\x1b\\)/g, "");
  const result = { version: runtime.version, hostId, opened, loadingMs: Date.now() - loadingStarted, numericInput: inputs.join(""), receivedDigits: raw.includes(digits), renderedDigits: text.includes(digits), modules };
  await page.screenshot({ path: path.join(output, "terminal.png") });
  await fs.writeFile(path.join(output, "result.json"), JSON.stringify(result, null, 2));
  console.log(JSON.stringify(result));
  if (result.numericInput !== digits || !result.receivedDigits || !result.renderedDigits) process.exitCode = 1;
} catch (error) {
  await page.screenshot({ path: path.join(output, "failure.png") }).catch(() => {});
  await fs.writeFile(path.join(output, "failure.json"), JSON.stringify({
    pathname: new URL(page.url()).pathname,
    message: error.message,
    opened,
    modules,
    text: (await page.locator("body").innerText().catch(() => "")).slice(0, 6000)
  }, null, 2));
  throw error;
} finally {
  if (opened) {
    // Only this context's new shell: clear the unexecuted digits, then close
    // its relay through the normal disconnect control.
    await page.locator(".xterm-helper-textarea").first().focus().catch(() => {});
    await page.keyboard.press("Control+u").catch(() => {});
    await page.getByRole("button", { name: /^(断开|Disconnect)$/i }).click().catch(() => {});
  }
  await context.close();
  await browser.close();
}
