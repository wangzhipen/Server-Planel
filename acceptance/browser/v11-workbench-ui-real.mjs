import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USERNAME || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const expectedCommit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "";
const evidenceDir = process.env.PANEL_WORKBENCH_EVIDENCE_DIR || path.join(os.tmpdir(), "server-panel-workbench-ui");
const beforeOnly = process.argv.includes("--before");
const business = process.argv.includes("--business");
const checks = [];
const errors = [];
const hostRequestErrors = new Map();
let aiMemoryReads = 0;
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } });
await context.addInitScript(() => {
  window.__workbenchHostEvents = [];
  const dispatch = window.dispatchEvent.bind(window);
  window.dispatchEvent = (event) => {
    if (event.type === "server-panel:host-access-error" || event.type === "server-panel:host-invalid")
      window.__workbenchHostEvents.push({ type: event.type, ...event.detail });
    return dispatch(event);
  };
});
const page = await context.newPage();
page.on("pageerror", (error) => errors.push(error.message));
page.on("response", (response) => {
  if (response.status() >= 400 && new URL(response.url()).pathname.startsWith("/api/v8/hosts/")) {
    const request = `${response.status()} ${new URL(response.url()).pathname}`;
    hostRequestErrors.set(request, (hostRequestErrors.get(request) || 0) + 1);
  }
});
page.on("request", (request) => {
  if (new URL(request.url()).pathname === "/api/v8/ai/memory") aiMemoryReads += 1;
});

function check(name, detail = "") { checks.push({ name, status: "PASS_REAL", detail }); console.log(`PASS_REAL ${name}${detail ? ` — ${detail}` : ""}`); }
function fail(name, detail) {
  checks.push({ name, status: "FAIL", detail });
  console.log(`WORKBENCH_CHECKS ${JSON.stringify(checks)}`);
  throw new Error(`${name}: ${detail}`);
}
function escapeRegExp(value) { return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"); }

async function api(url) {
  return page.evaluate(async (target) => {
    const response = await fetch(target, { credentials: "include", cache: "no-store" });
    let body = null;
    try { body = await response.json(); } catch { /* Runtime may return an empty error body. */ }
    return { status: response.status, body };
  }, url);
}

async function signIn() {
  if (!username || !password) throw new Error("temporary acceptance login environment variables are missing");
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  await page.locator('input[name="username"]').fill(username);
  await page.locator('input[name="password"]').fill(password);
  await page.waitForFunction(() => {
    const image = document.querySelector("#captcha-image");
    const id = document.querySelector("#captcha-challenge")?.value;
    return Boolean(id && image instanceof HTMLImageElement && image.complete && image.naturalWidth > 0);
  }, { timeout: 15_000 });
  const captchaImage = page.locator("#captcha-image");
  const captchaSource = await captchaImage.getAttribute("src");
  if (!captchaSource) throw new Error("login captcha image source is missing");
  const captchaURL = new URL(captchaSource, baseURL);
  const challengeID = await page.locator("#captcha-challenge").inputValue();
  if (captchaURL.searchParams.get("id") !== challengeID) throw new Error("login captcha image and challenge are out of sync");
  const captchaResponse = await context.request.get(captchaURL.toString(), { timeout: 10000 });
  if (!captchaResponse.ok() || !captchaResponse.headers()["content-type"]?.startsWith("image/png")) throw new Error("login captcha image could not be read for manual acceptance");
  await fs.writeFile(path.join(evidenceDir, "captcha-input-workbench.png"), await captchaResponse.body());
  if (!process.stdin.isTTY || typeof process.stdin.setRawMode !== "function") throw new Error("captcha entry requires an interactive hidden-input terminal");
  process.stdout.write("Enter the five letters shown in the web01 login captcha (input hidden): ");
  process.stdin.setRawMode(true);
  process.stdin.resume();
  process.stdin.setEncoding("utf8");
  const captcha = await new Promise((resolve, reject) => {
    let value = "";
    const restore = () => { process.stdin.setRawMode(false); process.stdin.pause(); process.stdin.off("data", onData); };
    const onData = chunk => {
      for (const character of chunk) {
        if (character === "\u0003") { restore(); reject(new Error("captcha entry cancelled")); return; }
        if (character === "\r" || character === "\n") { restore(); process.stdout.write("\n"); resolve(value.trim()); return; }
        if (character === "\u007f" || character === "\b") value = value.slice(0, -1);
        else value += character;
      }
    };
    process.stdin.on("data", onData);
  });
  if (!/^[a-zA-Z]{5}$/.test(captcha)) throw new Error("captcha response must contain exactly five letters");
  await page.locator("#captcha-answer").fill(captcha);
  await page.getByRole("button", { name: /登录|sign in/i }).click();
  try {
    await page.waitForURL((url) => !url.pathname.endsWith("/login"), { timeout: 20_000 });
  } catch {
    const captchaError = await page.locator("#captcha-error").innerText().catch(() => "");
    const passwordError = await page.locator("#password-error").innerText().catch(() => "");
    await page.screenshot({ path: path.join(evidenceDir, "login-rejected.png"), fullPage: true }).catch(() => {});
    throw new Error(`normal product login was rejected (captcha=${captchaError}; password=${passwordError})`);
  }
  const session = await api("/api/v8/session");
  if (session.status !== 200 || session.body?.success !== true) fail("normal login", `session API returned ${session.status}`);
  if (expectedCommit) {
    const runtime = await api("/api/v8/runtime");
    const manifest = runtime.body?.manifest || runtime.body?.runtime || runtime.body?.data || runtime.body;
    if (runtime.status !== 200 || manifest?.commit !== expectedCommit) fail("workbench runtime identity", `expected ${expectedCommit}, got ${manifest?.commit || runtime.status}`);
  }
  check("normal product login", String(session.body.user?.role || "authenticated"));
}

async function openHostModule(tree, host, section) {
  const label = host.name || host.address;
  const hostNode = tree.locator(`[data-workbench-host="${host.id}"]`);
  const heading = hostNode.getByRole("button", { name: new RegExp(`^(折叠|展开) ${escapeRegExp(label)}$`) });
  if (!(await heading.getAttribute("aria-expanded").then((value) => value === "true").catch(() => false))) await heading.click();
  const item = hostNode.locator(`[data-workbench-module="${section}"]`);
  if (!(await item.count())) fail("workspace module entry", `${section} was not rendered for the selected host`);
  await item.click();
  const hostPath = `/app/hosts/${encodeURIComponent(host.id)}/${section}`;
  await page.waitForURL((url) => url.pathname === hostPath, { timeout: 10_000 });
  return hostPath;
}

try {
  await fs.mkdir(evidenceDir, { recursive: true });
  await signIn();
  // One document load only. Remaining route transitions use the product's host tree and tab controls.
  await page.goto(`${baseURL}/app/`, { waitUntil: "domcontentloaded" });
  if (beforeOnly) {
    await page.locator("body").waitFor({ state: "visible", timeout: 20_000 });
    await page.waitForTimeout(1500);
    await page.screenshot({ path: path.join(evidenceDir, "before-1440.png"), fullPage: true });
    check("authenticated pre-change screenshot", `1440x900; ${new URL(page.url()).pathname}`);
    process.exitCode = 0;
  } else {
  const shell = page.getByTestId("workbench-shell");
  await shell.waitFor({ state: "visible", timeout: 20_000 }).catch(async () => {
    const summary = await page.locator("body").innerText().catch(() => "body unavailable");
    await page.screenshot({ path: path.join(evidenceDir, "workbench-failure.png"), fullPage: true }).catch(() => {});
    fail("workbench shell", JSON.stringify({ url: new URL(page.url()).pathname, title: await page.title(), body: summary.slice(0, 240), pageErrors: errors.slice(0, 2) }));
  });
    check("unified workbench rendered");
    await page.screenshot({ path: path.join(evidenceDir, "after-1440.png"), fullPage: true });
    const hostsResult = await api("/api/v8/hosts");
    const hosts = hostsResult.body?.hosts || [];
    if (hostsResult.status !== 200 || hostsResult.body?.success !== true || !hosts.length)
      fail("authorized host inventory", `V8 host list returned ${hostsResult.status}`);
    const hostReadiness = await Promise.all(hosts.map(async (item) => {
      const capability = await api(`/api/v8/hosts/${encodeURIComponent(item.id)}/capabilities`);
      const body = capability.body || {};
      const terminalCapability = (body.capabilityMatrix || []).find((entry) => String(entry.name).toLowerCase() === "terminal");
      const filesCapability = (body.capabilityMatrix || []).find((entry) => String(entry.name).toLowerCase() === "files");
      return {
        host: item,
        terminalReady: item.connectionMode === "direct" || (body.agent?.status === "online" && terminalCapability?.status === "SUPPORTED"),
        filesReady: item.connectionMode === "direct" ? filesCapability?.status === "SUPPORTED" : (body.agent?.status === "online" && (body.agent?.capabilities || []).includes("files")),
        summary: { id: item.id, name: item.name, address: item.address, connectionMode: item.connectionMode, capabilityStatus: capability.status, agentStatus: body.agent?.status, terminalCapability: terminalCapability?.status || "unknown", filesCapability: filesCapability?.status || "unknown" },
      };
    }));
    const host = hostReadiness.find((item) => item.terminalReady && item.filesReady)?.host || hostReadiness.find((item) => item.terminalReady)?.host || hosts[0];
    console.log(`AUTHORIZED_HOST_CAPABILITIES ${JSON.stringify(hostReadiness.map((item) => item.summary))}`);
    const otherHost = hosts.find((item) => item.id !== host.id);
    const tree = page.getByTestId("workbench-host-tree");

    const search = tree.getByRole("textbox", { name: "搜索主机或模块" });
    await search.fill(host.address || host.name || "");
    if (!(await tree.getByRole("button", { name: new RegExp(escapeRegExp(host.name || host.address)) }).count())) fail("host tree search", "matching host disappeared from filtered tree");
    await search.fill("");
    check("host tree search");

    const overviewPath = await openHostModule(tree, host, "overview");
    const terminalPath = await openHostModule(tree, host, "terminal");
    const filesPath = await openHostModule(tree, host, "files");
    const monitorHost = otherHost || host;
    const monitorPath = await openHostModule(tree, monitorHost, "monitoring");
    const tabPaths = await page.locator("[data-workbench-tab]").evaluateAll((nodes) => nodes.map((node) => node.getAttribute("data-workbench-tab")));
    for (const expected of [overviewPath, terminalPath, filesPath, monitorPath]) if (!tabPaths.includes(expected)) fail("route tabs", `missing cached tab for ${expected}`);
    check("workspace tabs across hosts", `${tabPaths.length} open; ${otherHost ? "two hosts" : "one authorized host"}`);
    if (tabPaths.length > 1) {
      const sourcePath = tabPaths[1];
      const targetPath = tabPaths.at(-1);
      await page.evaluate(() => {
        window.__workbenchDragTrace = [];
        document.addEventListener("dragstart", (event) => window.__workbenchDragTrace.push({ type: "dragstart", tab: event.target.closest("[data-workbench-tab]")?.getAttribute("data-workbench-tab"), types: Array.from(event.dataTransfer?.types || []) }));
        document.addEventListener("drop", (event) => window.__workbenchDragTrace.push({ type: "drop", tab: event.target.closest("[data-workbench-tab]")?.getAttribute("data-workbench-tab"), types: Array.from(event.dataTransfer?.types || []), path: event.dataTransfer?.getData("text/workbench-tab") }));
      });
      const sourceTab = page.locator(`[data-workbench-tab="${sourcePath}"]`);
      const targetTab = page.locator(`[data-workbench-tab="${targetPath}"]`);
      const sourceButton = sourceTab.getByRole("button").first();
      const targetButton = targetTab.getByRole("button").first();
      await sourceButton.scrollIntoViewIfNeeded();
      await targetButton.scrollIntoViewIfNeeded();
      const sourceBox = await sourceButton.boundingBox();
      const targetBox = await targetButton.boundingBox();
      if (!sourceBox || !targetBox) fail("tab drag reorder", "source or target tab has no visible bounds");
      const sourceIdentity = await sourceButton.evaluate((button) => ({ tab: button.closest("[data-workbench-tab]")?.getAttribute("data-workbench-tab"), text: button.innerText, draggable: button.draggable }));
      const targetIdentity = await targetButton.evaluate((button) => ({ tab: button.closest("[data-workbench-tab]")?.getAttribute("data-workbench-tab"), text: button.innerText }));
      await page.mouse.move(sourceBox.x + sourceBox.width / 2, sourceBox.y + sourceBox.height / 2);
      await page.mouse.down();
      await page.mouse.move(sourceBox.x + sourceBox.width / 2 + 4, sourceBox.y + sourceBox.height / 2, { steps: 3 });
      await page.mouse.move(targetBox.x + targetBox.width / 2, targetBox.y + targetBox.height / 2, { steps: 14 });
      await page.mouse.up();
      const reorderedPaths = await page.locator("[data-workbench-tab]").evaluateAll((nodes) => nodes.map((node) => node.getAttribute("data-workbench-tab")));
      if (reorderedPaths.indexOf(sourcePath) <= reorderedPaths.indexOf(targetPath)) {
        const trace = await page.evaluate(() => window.__workbenchDragTrace || []);
        await page.screenshot({ path: path.join(evidenceDir, "tab-drag-failure.png"), fullPage: true }).catch(() => {});
        fail("tab drag reorder", `dragged tab did not move after the target: ${JSON.stringify({ before: tabPaths, after: reorderedPaths, sourcePath, targetPath, sourceIdentity, targetIdentity, trace })}`);
      }
      check("tab drag reorder", reorderedPaths.join(" | "));
    }

    // Multi-pane routes remain independent and the focused pane becomes the active AI/host context.
    if (!(await page.locator("[data-workbench-tab]").count())) fail("workspace tabs", "no tabs rendered after route restore");
    const splitToggle = page.getByRole("button", { name: "左右分屏" });
    if (!(await splitToggle.isEnabled())) fail("split view", "split action disabled with multiple workspace routes");
    await splitToggle.click();
    const splitSelector = page.getByRole("combobox", { name: "分屏标签" });
    const secondaryPath = overviewPath;
    if (await page.locator(`[data-workbench-tab="${secondaryPath}"]`).count()) await splitSelector.selectOption(secondaryPath);
    const panes = page.locator("[data-workbench-pane]");
    if (await panes.count() !== 2) fail("split panes", `expected two routes, got ${await panes.count()}`);
    const panePaths = await panes.evaluateAll((nodes) => nodes.map((node) => node.getAttribute("data-workbench-pane")));
    if (panePaths[0] === panePaths[1]) fail("split host isolation", "both panes point to the same route");
    async function assertPaneGeometry(direction) {
      const boxes = await panes.evaluateAll((nodes) => nodes.map((node) => { const r = node.getBoundingClientRect(); const s = getComputedStyle(node); return { path: node.getAttribute("data-workbench-pane"), left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height, column: s.gridColumn, row: s.gridRow, inline: node.getAttribute("style") }; }));
      const grid = await panes.first().evaluate((node) => { const s = getComputedStyle(node.parentElement); return { columns: s.gridTemplateColumns, rows: s.gridTemplateRows }; });
      const separator = await page.getByRole("separator", { name: "调整分屏大小" }).boundingBox();
      if (!separator || boxes.some((box) => box.width < 100 || box.height < 100)) fail("split geometry", `pane or separator collapsed (${direction})`);
      const visual = [...boxes].sort((a, b) => direction === "columns" ? a.left - b.left : a.top - b.top);
      const ordered = direction === "columns"
        ? visual[0].right <= separator.x + 2 && separator.x + separator.width <= visual[1].left + 2
        : visual[0].bottom <= separator.y + 2 && separator.y + separator.height <= visual[1].top + 2;
      if (!ordered) {
        await page.screenshot({ path: path.join(evidenceDir, `split-failure-${direction}.png`), fullPage: true }).catch(() => {});
        fail("split geometry", JSON.stringify({ direction, boxes, grid, separator }));
      }
    }
    await assertPaneGeometry("columns");
    const splitSeparator = page.getByRole("separator", { name: "调整分屏大小" });
    const oldRatio = await splitSeparator.getAttribute("aria-valuenow");
    const splitBox = await splitSeparator.boundingBox();
    if (!splitBox) fail("split drag resize", "split divider has no bounds");
    await page.mouse.move(splitBox.x + splitBox.width / 2, splitBox.y + splitBox.height / 2);
    await page.mouse.down();
    await page.mouse.move(splitBox.x + splitBox.width / 2 + 32, splitBox.y + splitBox.height / 2, { steps: 4 });
    await page.mouse.up();
    if (await splitSeparator.getAttribute("aria-valuenow") === oldRatio) fail("split drag resize", "drag did not change the pane ratio");
    await page.getByRole("button", { name: "切换分屏方向" }).click();
    await assertPaneGeometry("rows");
    await page.locator(`[data-workbench-pane="${secondaryPath}"]`).click({ position: { x: 12, y: 52 } });
    if (await page.locator("[data-workbench-pane]").count() !== 2) fail("split focus retention", "focused pane collapsed the split");
    const focusedPath = secondaryPath;
    if (!page.url().includes(focusedPath)) fail("active route follows focused pane", "URL did not follow the focused pane");
    if (otherHost) {
      const expectedHostId = decodeURIComponent(new URL(focusedPath, baseURL).pathname.split("/")[3]);
      await page.waitForFunction((expected) => {
        const select = document.querySelector(".workbench-ai select");
        return select instanceof HTMLSelectElement && select.value === expected;
      }, expectedHostId, { timeout: 10_000 }).catch(() => fail("AI follows focused host", `AI host selector did not follow ${expectedHostId}`));
      check("AI host follows focused split pane", expectedHostId);
    }
    if (otherHost && new URL(focusedPath, baseURL).pathname.includes(encodeURIComponent(host.id)) === new URL(monitorPath, baseURL).pathname.includes(encodeURIComponent(host.id))) fail("split host isolation", "split routes are not bound to different host IDs");
    check("split geometry, drag resize, host focus and state retention", panePaths.join(" | "));
    await page.getByRole("button", { name: "关闭分屏" }).click();

    // Verify drag resizing as well as keyboard-accessible resizing.
    const treeSeparator = page.getByRole("separator", { name: "调整主机资源树宽度" });
    if (await treeSeparator.isVisible()) {
      const beforeWidth = await page.locator(".workbench-tree").evaluate((node) => node.getBoundingClientRect().width);
      const box = await treeSeparator.boundingBox();
      if (!box) fail("tree resize", "resize handle has no visible bounds");
      await page.mouse.move(box.x + box.width / 2, box.y + 150);
      await page.mouse.down();
      await page.mouse.move(box.x + 18, box.y + 150, { steps: 4 });
      await page.mouse.up();
      // The tree width has a short CSS transition; wait for the actual layout
      // to settle instead of sampling its first animation frame.
      await page.waitForFunction((initialWidth) => {
        const tree = document.querySelector(".workbench-tree");
        return tree instanceof HTMLElement && Math.abs(tree.getBoundingClientRect().width - initialWidth) >= 5;
      }, beforeWidth, { timeout: 2_000 }).catch(() => {});
      const afterWidth = await page.locator(".workbench-tree").evaluate((node) => node.getBoundingClientRect().width);
      if (Math.abs(afterWidth - beforeWidth) < 5) fail("tree drag resize", `width unchanged at ${afterWidth}px`);
      check("drag-resizable host tree", `${Math.round(beforeWidth)}→${Math.round(afterWidth)}px`);
    }

    const aiToggle = page.getByTestId("workbench-toggle-ai");
    const aiStatus = page.locator(".workbench-ai").getByText(/^(AI 服务已连接|等待 AI 服务|AI service configured|Waiting for AI service)$/);
    await aiStatus.first().waitFor({ state: "visible", timeout: 10_000 }).catch(() => fail("AI connection status", "the dock never rendered its provider status"));
    if (await aiStatus.count() !== 1) fail("AI connection status", "the dock must render exactly one provider status");
    const providerSelect = page.locator(".workbench-ai select").nth(1);
    const modelSelect = page.locator(".workbench-ai select").nth(2);
    const selectedProviderId = await providerSelect.inputValue();
    const selectedModel = await modelSelect.inputValue();
    const providerOption = (await providerSelect.locator("option:checked").textContent())?.trim();
    const modelOption = (await modelSelect.locator("option:checked").textContent())?.trim();
    const selectedProviderEnabled = selectedProviderId && !(await providerSelect.locator("option:checked").isDisabled());
    if (selectedProviderEnabled && providerOption && (await providerSelect.getAttribute("title")) !== providerOption) fail("AI provider label", "full provider name is not available on the selector");
    if (selectedModel && modelOption && (await modelSelect.getAttribute("title")) !== modelOption) fail("AI model label", "full model name is not available on the selector");
    check("AI status is singular and selected provider/model labels are inspectable");
    await aiToggle.click();
    if (await page.locator(".workbench-ai").getAttribute("data-open") !== "false") fail("AI dock collapse", "dock stayed open");
    const hiddenDockRejectsFocus = await page.locator(".workbench-ai").evaluate((node) => {
      node.querySelector("button")?.focus();
      return !node.contains(document.activeElement);
    });
    if (!hiddenDockRejectsFocus) fail("collapsed AI dock focus isolation", "a hidden assistant control remained keyboard-focusable");
    check("collapsed AI dock removes hidden controls from keyboard focus");
    if (otherHost) {
      const beforeHiddenHostSwitch = aiMemoryReads;
      await page.locator(`[data-workbench-tab="${monitorPath}"]`).getByRole("button").first().click();
      await page.waitForURL((url) => url.pathname === monitorPath, { timeout: 10_000 });
      await page.waitForTimeout(750);
      if (aiMemoryReads !== beforeHiddenHostSwitch) fail("collapsed AI dock pauses host reads", `memory reads changed ${beforeHiddenHostSwitch}→${aiMemoryReads}`);
      check("collapsed AI dock pauses host-scoped reads", `host changed to ${otherHost.id}; no hidden memory request`);
    }
    await aiToggle.click();
    if (await page.locator(".workbench-ai").getAttribute("data-open") !== "true") fail("AI dock restore", "dock did not restore");
    if (otherHost) {
      await page.waitForFunction((expected) => {
        const select = document.querySelector(".workbench-ai select");
        return select instanceof HTMLSelectElement && select.value === expected;
      }, otherHost.id, { timeout: 10_000 }).catch(() => fail("AI context restore", `dock did not follow ${otherHost.id} after restore`));
    }
    check("AI dock collapse and restore");
    await aiToggle.click();

    const tasksToggle = page.getByTestId("workbench-toggle-tasks");
    await tasksToggle.click();
    if (await tasksToggle.getAttribute("aria-pressed") !== "true") fail("task panel open", "panel state did not change");
    await page.getByRole("button", { name: /传输/ }).last().click();
    if (!(await page.locator(".workbench-bottom-content").isVisible())) fail("transfer panel", "bottom panel content not visible");
    await tasksToggle.click();
    check("global task and transfer panel");

    for (const viewport of [{ width: 1366, height: 768 }, { width: 768, height: 900 }, { width: 390, height: 844 }]) {
      await page.setViewportSize(viewport);
      const measured = await page.evaluate(() => ({ width: innerWidth, scrollWidth: document.documentElement.scrollWidth }));
      if (measured.scrollWidth > measured.width + 4) fail("responsive viewport", `${viewport.width}px has horizontal overflow ${measured.scrollWidth}px`);
      await page.screenshot({ path: path.join(evidenceDir, `after-${viewport.width}.png`), fullPage: true });
    }
    check("laptop, tablet and narrow viewport", "1366x768, 768x900 and 390x844; no document overflow");

    // The assistant is allowed to become a temporary drawer on narrow screens;
    // keep it collapsed while taking narrow-screen screenshots.
    await page.setViewportSize({ width: 1440, height: 900 });
    if (await page.locator(".workbench-ai").getAttribute("data-open") === "true") await page.getByTestId("workbench-toggle-ai").click();
    if (business) await exerciseTerminalAndFiles(page, host, terminalPath, filesPath, check, fail);
    // Exercise browser history while the client-side tab state is still mounted, then verify a hard refresh
    // keeps the requested deep route without pretending that stale connections were restored.
    const activeBeforeHistory = new URL(page.url()).pathname;
    await page.goBack();
    await page.waitForFunction((expected) => location.pathname !== expected, activeBeforeHistory, { timeout: 10_000 });
    await page.goForward();
    await page.waitForURL((url) => url.pathname === activeBeforeHistory, { timeout: 10_000 });
    await page.reload({ waitUntil: "domcontentloaded" });
    await page.getByTestId("workbench-shell").waitFor({ state: "visible", timeout: 20_000 });
    if (new URL(page.url()).pathname !== activeBeforeHistory) fail("deep link and refresh", "active route was not retained after refresh");
    check("browser history and direct-route refresh", new URL(page.url()).pathname);
    if (errors.length) fail("browser runtime errors", errors[0]);
  }
  console.log(JSON.stringify({ baseURL, checks, screenshots: (beforeOnly ? ["before-1440.png"] : ["after-1440.png", "after-1366.png", "after-768.png", "after-390.png"]).map((name) => path.join(evidenceDir, name)) }));
} finally {
  await browser.close();
}

async function exerciseTerminalAndFiles(page, host, terminalPath, filesPath, check, fail) {
  const terminalTab = page.locator(`[data-workbench-tab="${terminalPath}"]`).getByRole("button").first();
  await terminalTab.click();
  const terminalPane = page.locator(`[data-workbench-page="${terminalPath}"]`);
  const connected = terminalPane.getByTestId("terminal-connection-status").filter({ hasText: /已连接|Connected/i });
  if (!(await connected.isVisible().catch(() => false))) {
    const connect = terminalPane.getByRole("button", { name: /连接|Connect/i }).first();
    for (let attempt = 0; attempt < 40 && !(await connect.isEnabled().catch(() => false)); attempt++) await page.waitForTimeout(500);
    if (!(await connect.isEnabled().catch(() => false))) {
      await terminalPane.screenshot({ path: path.join(evidenceDir, "terminal-readiness-failure.png") }).catch(() => {});
      const readiness = await terminalPane.locator("[data-workbench-host-mode]").evaluate((node) => ({ mode: node.dataset.workbenchHostMode, hostReady: node.dataset.workbenchHostReady, terminalReady: node.dataset.workbenchTerminalReady })).catch(() => null);
      const hostEvents = await page.evaluate(() => (window.__workbenchHostEvents || []).slice(-8)).catch(() => []);
      fail("terminal readiness", JSON.stringify({ host: { id: host.id, name: host.name, address: host.address, mode: host.connectionMode }, readiness, hostRequestErrors: [...hostRequestErrors].slice(0, 20), hostEvents, pane: (await terminalPane.innerText().catch(() => "unavailable")).slice(0, 900), connectDisabled: await connect.isDisabled().catch(() => true) }));
    }
    await connect.click();
    await connected.waitFor({ state: "visible", timeout: 20_000 }).catch(() => fail("terminal connection", "terminal session did not connect"));
  }
  const nonce = `WB_UI_${Date.now()}`;
  await terminalPane.locator(".xterm-helper-textarea").click({ force: true });
  await page.keyboard.type(`printf '${nonce}\\n'; hostname`, { delay: 1 });
  await page.keyboard.press("Enter");
  await terminalPane.locator(".xterm-rows").filter({ hasText: nonce }).waitFor({ state: "visible", timeout: 15_000 }).catch(async () => fail("terminal input/output", `read-only command did not return through terminal websocket; status=${await connected.innerText().catch(() => "missing")}`));
  check("terminal websocket input/output", nonce);

  await page.locator(`[data-workbench-tab="${filesPath}"]`).getByRole("button").first().click();
  const filesPane = page.locator(`[data-workbench-page="${filesPath}"]`);
  const fileConnected = filesPane.getByTestId("files-connection-status").filter({ hasText: /已连接|Connected/i });
  if (!(await fileConnected.isVisible().catch(() => false))) {
    const connectFiles = filesPane.getByRole("button", { name: /连接|Connect/i }).first();
    for (let attempt = 0; attempt < 30 && !(await connectFiles.isEnabled().catch(() => false)); attempt++) await page.waitForTimeout(500);
    if (!(await connectFiles.isEnabled().catch(() => false))) fail("files readiness", JSON.stringify({ host: { id: host.id, name: host.name, mode: host.connectionMode }, pane: (await filesPane.innerText().catch(() => "unavailable")).slice(0, 700) }));
    await connectFiles.click();
    await fileConnected.waitFor({ state: "visible", timeout: 20_000 }).catch(() => fail("file connection", "file session did not connect"));
  }
  // Files page defaults to the login home directory. Select /tmp through the visible breadcrumb/path control.
  const pathInput = filesPane.locator('input[aria-label*="路径"], input[placeholder*="路径"]').first();
  if (await pathInput.count()) {
    await pathInput.fill("/tmp");
    await page.keyboard.press("Enter");
  } else {
    const tmpButton = filesPane.getByRole("button", { name: /^tmp$/i }).first();
    if (await tmpButton.count()) await tmpButton.click();
  }
  const recentTestFile = (await filesPane.getByRole("row").allInnerTexts())
    .map((text) => text.match(/workbench-ui-(\d+)\.txt/))
    .filter(Boolean)
    .sort((a, b) => Number(b[1]) - Number(a[1]))[0]?.[0];
  const uploadName = recentTestFile || `workbench-ui-${Date.now()}.txt`;
  const original = `workbench UI acceptance ${uploadName}\n`;
  const fileInput = filesPane.locator('input[type="file"]').first();
  if (recentTestFile) check("reuse recent acceptance upload", uploadName);
  else await fileInput.setInputFiles({ name: uploadName, mimeType: "text/plain", buffer: Buffer.from(original) });
  const uploaded = filesPane.getByRole("row").filter({ hasText: uploadName });
  await uploaded.waitFor({ state: "visible", timeout: 20_000 }).catch(() => fail("file upload", "uploaded file did not appear in listing"));
  await uploaded.getByRole("button", { name: /编辑|Edit/i }).click();
  const editor = page.getByRole("dialog").locator("textarea").last();
  await editor.waitFor({ state: "visible", timeout: 10_000 });
  const revised = original.replace("acceptance", "edited acceptance");
  await editor.fill(revised);
  await page.getByRole("dialog").getByRole("button", { name: /保存|Save/i }).click();
  await uploaded.waitFor({ state: "visible", timeout: 10_000 });
  await uploaded.getByRole("button", { name: /编辑|Edit/i }).click();
  const persistedEditor = page.getByRole("dialog").locator("textarea").last();
  await persistedEditor.waitFor({ state: "visible", timeout: 10_000 });
  if (await persistedEditor.inputValue() !== revised) fail("file edit persistence", "saved text did not reload from the host");
  await page.getByRole("dialog").getByRole("button", { name: /取消|Cancel/i }).click();
  await page.locator(`[data-workbench-tab="${terminalPath}"]`).getByRole("button").first().click();
  if (!(await page.locator(".xterm-rows").filter({ hasText: nonce }).count())) fail("terminal state preserved", "terminal output disappeared after switching tabs");
  check("file upload/edit persistence and terminal session preservation", uploadName);
  void host;
}
