#!/usr/bin/env node

/**
 * Browser flows on a real installation (the Install workflow, after
 * install.sh, with the panel host's own Agent): what a person does with the
 * mouse and keyboard, checked by what lands on the machine.
 *
 *   files     open a file in the file manager, edit it and save it
 *   terminal  type a command in the web terminal and press Enter
 *   cron      create a scheduled task, run it now and delete it
 *   users     create a user, find it in the list and delete it
 *
 * ci-smoke.mjs only opens pages; these press the buttons. The work folder
 * (FLOW_DIR, default /srv/sp-flow) must exist and be writable by this user
 * and by the Agent; the Agent's unit keeps its own /tmp, so it is not there.
 *
 *   PANEL_BASE_URL=https://127.0.0.1:8443 PANEL_USER=admin PANEL_PASSWORD=... \
 *     node acceptance/browser/flows.mjs --output build/browser-flows
 *
 * The password is read from the environment and never printed. A screenshot
 * is kept for every flow that fails.
 */
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import crypto from "node:crypto";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repo = fileURLToPath(new URL("../../", import.meta.url));
const { chromium } = require(require.resolve("playwright", { paths: [path.join(repo, "frontend")] }));

const args = process.argv.slice(2);
const outputIndex = args.indexOf("--output");
const output = path.resolve(outputIndex >= 0 ? args[outputIndex + 1] : path.join(repo, "build", "browser-flows"));
fs.mkdirSync(output, { recursive: true });

const base = (process.env.PANEL_BASE_URL || "").replace(/\/$/, "");
const username = process.env.PANEL_USER || "";
const password = process.env.PANEL_PASSWORD || "";
const folder = process.env.FLOW_DIR || "/srv/sp-flow";
if (!base || !username || !password) {
  console.error("set PANEL_BASE_URL, PANEL_USER and PANEL_PASSWORD");
  process.exit(2);
}

const tag = crypto.randomBytes(3).toString("hex");
const failures = [];
const exact = (zh, en) => new RegExp(`^\\s*(${zh}|${en})\\s*$`);
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

async function until(test, timeoutMs, everyMs = 500) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      if (await test()) return true;
    } catch { /* not yet */ }
    await sleep(everyMs);
  }
  return false;
}

function browserPath() {
  if (process.env.PANEL_ACCEPTANCE_BROWSER_PATH) return process.env.PANEL_ACCEPTANCE_BROWSER_PATH;
  for (const candidate of ["/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium"]) {
    if (fs.existsSync(candidate)) return candidate;
  }
  return undefined;
}

// A host page shows the panel host once it is picked (it is the only one).
async function pickHost(page) {
  const select = page.getByLabel(exact("选择主机", "Select host")).first();
  if (await select.isVisible().catch(() => false)) {
    const value = await select.inputValue().catch(() => "");
    if (!value) await select.selectOption({ index: 1 });
  }
}

async function open(page, pathname) {
  await page.goto(base + pathname, { waitUntil: "domcontentloaded", timeout: 30000 });
  await page.waitForLoadState("networkidle", { timeout: 15000 }).catch(() => {});
  // Anything else that opened over the page by itself (a notice) is closed.
  if (await page.getByRole("dialog").or(page.getByRole("alertdialog")).first().isVisible().catch(() => false)) {
    await page.keyboard.press("Escape");
  }
  await pickHost(page);
}

// What the page showed when a flow failed: the screenshots stay in CI, so the
// log says it in words too.
async function describe(page) {
  const url = new URL(page.url()).pathname;
  const dialogs = await page.getByRole("dialog").or(page.getByRole("alertdialog")).allInnerTexts().catch(() => []);
  const buttons = await page.getByRole("button").evaluateAll((nodes) => nodes
    .filter((node) => node.offsetParent !== null)
    .map((node) => (node.getAttribute("aria-label") || node.textContent || "").trim().replace(/\s+/g, " "))
    .filter(Boolean).slice(0, 40)).catch(() => []);
  return `     at ${url}${dialogs.length ? `; open dialog: ${dialogs.map((text) => text.replace(/\s+/g, " ").slice(0, 160)).join(" | ")}` : ""}\n     buttons: ${buttons.join(" · ").slice(0, 900)}`;
}

// confirmDialog presses the confirm button of the panel's own confirmation.
async function confirmDialog(page, zh, en) {
  const dialog = page.getByRole("alertdialog").or(page.getByRole("dialog")).last();
  await dialog.getByRole("button", { name: exact(zh, en) }).click();
}

const flows = {
  async files(page) {
    const file = path.join(folder, `note-${tag}.txt`);
    fs.writeFileSync(file, "before\n");
    const text = `after ${tag}`;
    await open(page, "/app/files");
    const connect = page.getByRole("button", { name: exact("连接", "Connect") }).first();
    if (await connect.isEnabled({ timeout: 30000 }).catch(() => false)) await connect.click();
    const where = page.getByLabel(exact("当前路径", "Current path"));
    await where.waitFor({ timeout: 30000 });
    await until(async () => (await where.inputValue()) !== "", 30000);
    await where.fill(folder);
    await page.getByRole("button", { name: exact("前往", "Go") }).click();
    const row = page.getByRole("row").filter({ hasText: path.basename(file) });
    await row.waitFor({ timeout: 30000 });
    await row.getByRole("button", { name: exact("编辑", "Edit") }).click();
    const editor = page.getByTestId("file-editor");
    const box = editor.locator(".cm-content").or(editor.getByRole("textbox")).first();
    await box.waitFor({ timeout: 30000 });
    await until(async () => /before/.test(await box.innerText().catch(() => "") || await box.inputValue().catch(() => "")), 15000);
    await box.click();
    await page.keyboard.press("ControlOrMeta+A");
    await page.keyboard.type(text);
    await editor.getByRole("button", { name: exact("保存", "Save") }).click();
    const saved = await until(() => fs.readFileSync(file, "utf8").trim() === text, 30000);
    if (!saved) throw new Error(`the file holds ${JSON.stringify(fs.readFileSync(file, "utf8"))}`);
    await editor.getByText(/内容与已保存版本一致|Matches the saved version/).waitFor({ timeout: 15000 });
    fs.rmSync(file, { force: true });
  },

  async terminal(page) {
    const marker = path.join(folder, `terminal-${tag}`);
    await open(page, "/app/terminal");
    const input = page.locator(".xterm-helper-textarea").first();
    if (!(await input.isVisible({ timeout: 20000 }).catch(() => false))) {
      const connect = page.getByRole("button", { name: /连接|Connect|重新连接|Reconnect/ }).first();
      if (await connect.isVisible().catch(() => false)) await connect.click();
    }
    await input.waitFor({ state: "attached", timeout: 30000 });
    // The prompt has to be there before the keys mean anything.
    await until(async () => (await page.locator(".xterm-rows").first().innerText()).trim().length > 0, 30000);
    await input.focus();
    await page.keyboard.type(`touch ${marker}`);
    await page.keyboard.press("Enter");
    const made = await until(() => fs.existsSync(marker), 30000);
    if (!made) throw new Error(`no ${marker} after the command; the screen shows: ${(await page.locator(".xterm-rows").first().innerText().catch(() => "")).slice(-300)}`);
    fs.rmSync(marker, { force: true });
  },

  async cron(page) {
    const name = `spflow${tag}`;
    const marker = path.join(folder, `cron-${tag}`);
    await open(page, "/app/cron");
    await page.getByRole("button", { name: /^\s*(新建任务|New task|新建第一个任务|Create the first task)\s*$/ }).first().click();
    const dialog = page.getByRole("dialog").last();
    await dialog.getByLabel(exact("任务名称", "Name")).fill(name);
    await dialog.getByPlaceholder("/usr/local/bin/sync.sh && echo done").fill(`touch ${marker}`);
    await dialog.getByRole("button", { name: exact("创建", "Create") }).click();
    // The panel's own task, not the same line listed again among the host's other crontab entries.
    const item = page.getByRole("listitem").filter({ hasText: name }).filter({ has: page.getByRole("button", { name: exact("执行", "Run") }) });
    await item.waitFor({ timeout: 30000 });
    await item.getByRole("button", { name: exact("执行", "Run") }).click();
    await confirmDialog(page, "执行", "Run");
    const ran = await until(() => fs.existsSync(marker), 60000);
    if (!ran) throw new Error(`running the task now made no ${marker}`);
    // Running it opens its log, sometimes a moment after the run ends; wait
    // for it and close it before going back to the list.
    const log = page.getByRole("dialog").filter({ hasText: /执行日志|Run log/ });
    if (await log.waitFor({ timeout: 15000 }).then(() => true, () => false)) {
      await page.keyboard.press("Escape");
      await log.waitFor({ state: "hidden", timeout: 5000 }).catch(async () => {
        await log.getByRole("button", { name: exact("关闭", "Close") }).first().click();
        await log.waitFor({ state: "hidden", timeout: 5000 });
      });
    }
    // The log can still open later than that and cover the list; close it
    // and try again rather than wait out the click.
    for (let attempt = 0; ; attempt++) {
      try {
        await item.getByRole("button", { name: exact("删除", "Delete") }).click({ timeout: 5000 });
        break;
      } catch (error) {
        if (attempt >= 3 || !(await log.isVisible())) throw error;
        await page.keyboard.press("Escape");
        await log.waitFor({ state: "hidden", timeout: 5000 }).catch(() => log.getByRole("button", { name: exact("关闭", "Close") }).first().click());
      }
    }
    await confirmDialog(page, "删除", "Delete");
    const gone = await until(async () => (await item.count()) === 0, 30000);
    if (!gone) throw new Error("the task is still listed after deleting it");
    fs.rmSync(marker, { force: true });
  },

  async users(page) {
    const name = `spflow${tag}`;
    await open(page, "/app/users");
    await page.getByRole("button", { name: exact("新建用户", "New user") }).first().click();
    const dialog = page.getByRole("dialog").last();
    await dialog.getByLabel(exact("用户名", "Username")).fill(name);
    await dialog.getByLabel(exact("初始密码", "Initial password")).fill(`Fl0w!${crypto.randomBytes(9).toString("base64url")}`);
    await dialog.getByRole("button", { name: exact("创建", "Create") }).click();
    const listed = async () => {
      const reply = await page.request.get(`${base}/api/v8/users`);
      const body = await reply.json();
      return (body.users || []).some((user) => user.username === name);
    };
    if (!(await until(listed, 30000))) throw new Error("the new user is not in the user list");
    await page.getByText(name, { exact: true }).first().click();
    await page.getByRole("button", { name: exact("删除用户", "Delete user") }).click();
    await confirmDialog(page, "删除", "Delete");
    if (!(await until(async () => !(await listed()), 30000))) throw new Error("the user is still there after deleting it");
  },
};

const browser = await chromium.launch({ headless: true, executablePath: browserPath(), args: ["--no-sandbox"] });
try {
  const context = await browser.newContext({ viewport: { width: 1366, height: 900 }, locale: "zh-CN", ignoreHTTPSErrors: true });
  // A first visit opens "what's new" over the page, which would take the
  // clicks and keys meant for it (lib/whats-new.ts).
  await context.addInitScript(() => {
    try { window.localStorage.setItem("sp.whatsNew.seen", "999999"); } catch { /* none */ }
  });
  const login = await context.newPage();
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
  await login.close();
  for (const [name, flow] of Object.entries(flows)) {
    const page = await context.newPage();
    const thrown = [];
    page.on("pageerror", (error) => thrown.push(String(error?.message || error).slice(0, 300)));
    try {
      await flow(page);
      if (thrown.length) throw new Error(`uncaught error: ${thrown[0]}`);
      console.log(`ok   ${name}`);
    } catch (error) {
      failures.push(name);
      console.log(`FAIL ${name}: ${String(error?.message || error).split("\n")[0]}`);
      console.log(await describe(page));
      await page.screenshot({ path: path.join(output, `${name}.png`), fullPage: true }).catch(() => {});
    } finally {
      await page.close().catch(() => {});
    }
  }
} finally {
  await browser.close();
}
console.log(`browser flows: ${Object.keys(flows).length} run, ${failures.length} failed${failures.length ? `; screenshots in ${path.relative(repo, output) || output}` : ""}`);
process.exit(failures.length ? 1 : 0);
