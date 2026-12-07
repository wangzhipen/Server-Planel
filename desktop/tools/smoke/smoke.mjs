#!/usr/bin/env node
// Reliability smoke test for the Windows client (plan C1, C8).
//
// Starts the built client with --portable --data-dir --debug-port against a
// fake panel on loopback and drives it through DevTools: first start (the
// connect screen), sign-in, opening tabs, side by side, the panel going away
// and coming back, the update check, the client acknowledging a request,
// a serverpanel:// link from a second launch and switching to a second panel. It measures the cold start, the
// idle memory of the whole process tree and what each extra tab costs, and
// fails when a budget is exceeded.
//
// Only page-level DOM actions are used: nothing types into Windows itself.
//
//   node tools/smoke/smoke.mjs <path-to-ServerPanel.exe> [--report out.json]
//
// Budgets can be scaled for slow machines with SMOKE_BUDGET_SCALE (e.g. 2).

import { spawn, execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync, mkdirSync } from "node:fs";
import http from "node:http";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const exe = resolve(process.argv[2] || "");
const reportIndex = process.argv.indexOf("--report");
const reportPath = reportIndex > 0 ? process.argv[reportIndex + 1] : "";
const scale = Number(process.env.SMOKE_BUDGET_SCALE || "1") || 1;

// Plan C8: interactive within 2 s of a cold start; an idle client and each
// extra tab within these limits (working set of the client and its WebView2
// processes).
export const BUDGETS = {
  coldStartMs: 2000,
  // The client and all its WebView2 processes; measured 469 MB on a
  // Windows 10 development machine (2026-11-15).
  idleMemoryMB: 550,
  perTabMB: 60,
};

const results = { checks: [], measures: {}, budgets: {}, failed: false };

function record(name, ok, detail = "") {
  results.checks.push({ name, ok, detail });
  if (!ok) results.failed = true;
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? "  " + detail : ""}`);
}

const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

// ---- the fake panel ----------------------------------------------------

/**
 * A panel that signs anyone in and answers every API call with an empty,
 * successful result. extra, if given, sees each request first and returns true
 * when it answered it (update-e2e.mjs serves its own update files that way).
 */
export function fakePanel(extra) {
  const seen = [];
  const json = (response, body, status = 200) => {
    response.writeHead(status, { "Content-Type": "application/json", "X-Api-Version": "v8" });
    response.end(JSON.stringify(body));
  };
  const handler = (request, response) => {
    const url = new URL(request.url, "http://panel");
    seen.push(`${request.method} ${url.pathname}`);
    if (extra?.(request, response, url)) return;
    const signedIn = /sp_session=ci/.test(request.headers.cookie || "");
    if (url.pathname === "/health") return json(response, { status: "ok" });
    if (url.pathname === "/login" && request.method === "GET") {
      if (signedIn) { response.writeHead(302, { Location: "/app/" }); return response.end(); }
      response.writeHead(200, { "Content-Type": "text/html; charset=utf-8", "X-Api-Version": "v8" });
      return response.end('<!doctype html><html><head><meta name="sp-theme" content="stone"><title>CI panel</title></head><body><form method="post"><input name="username"><input name="password" type="password"></form></body></html>');
    }
    if (url.pathname === "/login" && request.method === "POST") {
      response.writeHead(302, { Location: "/app/", "Set-Cookie": "sp_session=ci; Path=/; HttpOnly; Max-Age=3600" });
      return response.end();
    }
    if (url.pathname === "/desktop/update.json") return json(response, { version: "0.0.1", size: 1, sha256: "", signature: "" });
    if (url.pathname === "/desktop/compat.json") return json(response, { minClient: "0.0.1" });
    if (url.pathname === "/desktop/changelog.json") return json(response, []);
    if (url.pathname === "/api/v8/session") return json(response, signedIn ? { success: true, user: { id: "ci", username: "ci", role: "admin" } } : { success: false }, signedIn ? 200 : 401);
    if (url.pathname.startsWith("/api/")) return json(response, { success: true, items: [], hosts: [], events: [], total: 0 });
    response.writeHead(404);
    response.end();
  };
  let server = null;
  return {
    seen,
    async start(port = 0) {
      server = http.createServer(handler);
      await new Promise((done) => server.listen(port, "127.0.0.1", done));
      return server.address().port;
    },
    async stop() {
      if (!server) return;
      server.closeAllConnections?.();
      await new Promise((done) => server.close(done));
      server = null;
    },
  };
}

// ---- DevTools --------------------------------------------------------

export async function pageTarget(port, deadline) {
  while (Date.now() < deadline) {
    try {
      const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
      const page = targets.find((target) => target.type === "page" && /^http:\/\/127\.0\.0\.1:\d+\//.test(target.url));
      if (page) return page;
    } catch { /* not up yet */ }
    await sleep(100);
  }
  throw new Error("no client window appeared on the DevTools port");
}

export async function connect(target) {
  const socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((done, fail) => { socket.onopen = done; socket.onerror = fail; });
  let next = 1;
  const pending = new Map();
  socket.onmessage = (event) => {
    const message = JSON.parse(event.data);
    if (message.id && pending.has(message.id)) {
      pending.get(message.id)(message);
      pending.delete(message.id);
    }
  };
  const send = (method, params = {}) => new Promise((done) => {
    const id = next++;
    pending.set(id, done);
    socket.send(JSON.stringify({ id, method, params }));
  });
  const evaluate = async (expression) => {
    const reply = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (reply.result?.exceptionDetails) return undefined;
    return reply.result?.result?.value;
  };
  return { send, evaluate, close: () => socket.close() };
}

export async function waitFor(page, expression, timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      if (await page.evaluate(expression)) return true;
    } catch { /* the page is navigating */ }
    await sleep(100);
  }
  return false;
}

// ---- the client ------------------------------------------------------

export function freePort() {
  return new Promise((done) => {
    const server = http.createServer();
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      server.close(() => done(port));
    });
  });
}

function launch(dataDir, debugPort) {
  const child = spawn(exe, ["--portable", `--data-dir=${dataDir}`, `--debug-port=${debugPort}`], { stdio: "ignore", detached: false });
  return child;
}

function stop(child) {
  try {
    execFileSync("taskkill", ["/PID", String(child.pid), "/T", "/F"], { stdio: "ignore" });
  } catch { /* already gone */ }
}

/** Working set of the client and every process under it (the WebView2 ones), in MB. */
export function treeMemoryMB(pid) {
  const script = `$all = Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,WorkingSetSize; $ids = @(${pid}); $grew = $true; while ($grew) { $grew = $false; foreach ($p in $all) { if (($ids -contains $p.ParentProcessId) -and -not ($ids -contains $p.ProcessId)) { $ids += $p.ProcessId; $grew = $true } } }; [int](($all | Where-Object { $ids -contains $_.ProcessId } | Measure-Object WorkingSetSize -Sum).Sum / 1MB)`;
  const out = execFileSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command", script], { encoding: "utf8" });
  return Number(out.trim());
}

const tabCount = "document.querySelectorAll('[role=tab]').length";
const byLabel = (zh, en) => `document.querySelector('[aria-label="${zh}"],[aria-label="${en}"]')`;

async function main() {
  if (!process.argv[2]) {
    console.error("usage: node tools/smoke/smoke.mjs <ServerPanel.exe> [--report out.json]");
    process.exit(2);
  }
  const root = mkdtempSync(join(tmpdir(), "sp-smoke-"));
  const panel = fakePanel();
  const panelPort = await panel.start();
  const second = fakePanel();
  const secondPort = await second.start();
  const children = [];
  try {
    // 0. Warm-up. The very first launch on a fresh machine also pays for
    // things a user's machine has already done: the virus scanner reading the
    // newly built exe and WebView2 setting up its runtime files. That first
    // launch is reported (firstLaunchMs) but not held to the budget; the
    // cold start below is a new client process with a new profile, as when a
    // user opens the client after a reboot.
    {
      const dataDir = join(root, "warm-up");
      mkdirSync(dataDir, { recursive: true });
      const debugPort = await freePort();
      const started = Date.now();
      const child = launch(dataDir, debugPort);
      children.push(child);
      try {
        const page = await connect(await pageTarget(debugPort, Date.now() + 60_000));
        await waitFor(page, "document.readyState === 'complete' && !!document.querySelector('input')", 60_000);
        results.measures.firstLaunchMs = Date.now() - started;
        console.log(`INFO  first launch (warm-up, not budgeted)  ${results.measures.firstLaunchMs} ms`);
        page.close();
      } catch (error) {
        console.log(`INFO  warm-up launch did not finish: ${error?.message || error}`);
      }
      stop(child);
      await sleep(1000);
    }

    // 1. Cold start: the connect screen, and how long it takes.
    {
      const dataDir = join(root, "first");
      mkdirSync(dataDir, { recursive: true });
      const debugPort = await freePort();
      const started = Date.now();
      const child = launch(dataDir, debugPort);
      children.push(child);
      const page = await connect(await pageTarget(debugPort, Date.now() + 30_000));
      const shown = await waitFor(page, "document.readyState === 'complete' && !!document.querySelector('input')", 30_000);
      const coldStart = Date.now() - started;
      results.measures.coldStartMs = coldStart;
      record("starts and shows the connect screen", shown, `${coldStart} ms`);
      page.close();
      stop(child);
    }

    // 2. A known panel: sign-in, tabs, side by side, memory.
    const dataDir = join(root, "signed-in");
    mkdirSync(dataDir, { recursive: true });
    writeFileSync(join(dataDir, "config.json"), JSON.stringify({
      panels: [{ id: "ci", name: "CI panel", url: `http://127.0.0.1:${panelPort}` }, { id: "ci2", name: "CI panel 2", url: `http://127.0.0.1:${secondPort}` }],
      current: "ci",
      closeAction: "quit",
      notify: false,
      lang: "en-US",
    }));
    const debugPort = await freePort();
    const child = launch(dataDir, debugPort);
    children.push(child);
    let page = await connect(await pageTarget(debugPort, Date.now() + 30_000));
    const loginShown = await waitFor(page, "!!document.querySelector('input[name=username]')", 30_000);
    record("shows the panel's sign-in", loginShown);
    if (loginShown) {
      await page.evaluate(`(() => {
        const set = (name, value) => { const input = document.querySelector('input[name=' + name + ']'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, value); input.dispatchEvent(new Event('input', { bubbles: true })); };
        set('username', 'ci'); set('password', 'ci-smoke');
        return true;
      })()`);
      await sleep(200);
      await page.evaluate("document.querySelector('button[type=submit]').click(), true");
    }
    // Signing in moves the window to the shell; follow it.
    await sleep(1000);
    page.close();
    page = await connect(await pageTarget(debugPort, Date.now() + 30_000));
    const shell = await waitFor(page, "!!document.querySelector('[role=tablist]')", 30_000);
    record("signs in and shows the tabs", shell);

    if (shell) {
      await sleep(3000);
      const idle = treeMemoryMB(child.pid);
      results.measures.idleMemoryMB = idle;
      const before = await page.evaluate(tabCount);
      const extra = 4;
      // The shell's own tab actions, exposed only with --debug-port.
      const pages = ["/app/monitoring", "/app/alerts", "/app/audit", "/app/hosts"];
      for (let index = 0; index < extra; index++) {
        await page.evaluate(`(window.__SP_SHELL__?.openTab(${JSON.stringify(pages[index])}), true)`);
        await sleep(800);
      }
      const after = await page.evaluate(tabCount);
      record("opens tabs", after >= before + extra, `${before} → ${after}`);
      await sleep(3000);
      const withTabs = treeMemoryMB(child.pid);
      const perTab = Math.max(0, Math.round((withTabs - idle) / Math.max(1, after - before)));
      results.measures.perTabMB = perTab;

      const split = await page.evaluate(`(() => { const button = ${byLabel("并排显示", "Side by side")}; if (!button) return false; button.click(); return true; })()`);
      const splitShown = split && await waitFor(page, "!!document.querySelector('.dt-panes.grid')", 5_000);
      record("shows two tabs side by side", Boolean(splitShown));

      // 3. The panel goes away and comes back.
      await panel.stop();
      const down = await waitFor(page, "!!document.querySelector('.dt-offline')", 90_000);
      record("says when the panel cannot be reached", down);
      await panel.start(panelPort);
      const back = await waitFor(page, "!document.querySelector('.dt-offline')", 90_000);
      record("carries on when the panel is back", back);

      // 4. The update check reached the panel (it starts 5 s after launch).
      const checked = await (async () => {
        const deadline = Date.now() + 30_000;
        while (Date.now() < deadline) {
          if (panel.seen.includes("GET /desktop/update.json") && panel.seen.includes("GET /desktop/compat.json")) return true;
          await sleep(500);
        }
        return false;
      })();
      record("checks the panel for a client update", checked);

      // 5. Requests the page waits on are acknowledged at once (B4, B10).
      const acked = await page.evaluate(`new Promise((done) => {
        const previous = window.__spNative;
        const finish = (value) => { window.__spNative = previous; done(value); };
        window.__spNative = (event) => { if (event.t === "ack" && event.req === "smoke-ack") finish(true); else previous?.(event); };
        window.chrome.webview.postMessage(JSON.stringify({ t: "checkUpdate", req: "smoke-ack" }));
        setTimeout(() => finish(false), 10000);
      })`);
      record("acknowledges a request from the page", acked === true);

      // 6. A serverpanel:// link from a second launch opens in this copy.
      const linkChild = spawn(exe, ["--portable", `--data-dir=${dataDir}`, "serverpanel://open?path=%2Fprobe"], { stdio: "ignore" });
      children.push(linkChild);
      const linked = await waitFor(page, "window.location.pathname === '/app/probe' || [...document.querySelectorAll('[role=tab]')].some((tab) => /probe/.test(tab.getAttribute('data-path') || tab.id || ''))", 15_000);
      record("opens a serverpanel:// link from a second launch", linked, linked ? "" : `on ${await page.evaluate("window.location.pathname")}`);

      // 7. A second panel: switching reaches it, and switching back returns.
      const before2 = second.seen.length;
      await page.evaluate(`(window.chrome.webview.postMessage(JSON.stringify({ t: "switchPanel", id: "ci2" })), true)`);
      const reached = await (async () => {
        const deadline = Date.now() + 20_000;
        while (Date.now() < deadline) {
          if (second.seen.length > before2) return true;
          await sleep(300);
        }
        return false;
      })();
      record("switches to a second panel", reached);
    }
    page.close();
    stop(child);

    // Budgets.
    for (const [name, limit] of Object.entries(BUDGETS)) {
      const value = results.measures[name];
      const allowed = limit * scale;
      results.budgets[name] = { value, limit: allowed };
      if (value === undefined) continue;
      record(`budget ${name}`, value <= allowed, `${value} (limit ${allowed})`);
    }
  } catch (error) {
    record("smoke run", false, String(error?.message || error));
  } finally {
    for (const child of children) stop(child);
    await panel.stop();
    await second.stop();
    try { rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 }); } catch { /* WebView2 may still hold files */ }
  }
  if (reportPath) writeFileSync(reportPath, JSON.stringify(results, null, 2));
  process.exit(results.failed ? 1 : 0);
}

if (process.argv[1] && import.meta.url.endsWith(process.argv[1].replace(/\\/g, "/").split("/").pop())) {
  void main();
}
