#!/usr/bin/env node

// Browser acceptance for the server-rendered login and image challenge.
// Credentials are read only from the process environment and never logged.
import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { stdin, stdout } from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const base = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const username = process.env.PANEL_ACCEPTANCE_ADMIN_USER || "";
const password = process.env.PANEL_ACCEPTANCE_ADMIN_PASSWORD || "";
const expectedCommit = process.env.PANEL_ACCEPTANCE_EXPECT_COMMIT || "";
const expectedVersion = process.env.PANEL_ACCEPTANCE_EXPECT_VERSION || "";
const screenshotDir = path.resolve(process.env.PANEL_ACCEPTANCE_SCREENSHOT_DIR || "docs/assets/login-ui");
if (!username || !password) throw new Error("acceptance credentials must be supplied through environment variables");

function note(label, status) { console.log(`${label}: ${status}`); }
function fail(message) { throw new Error(message); }
async function waitForCaptcha(page) {
  await page.waitForFunction(() => {
    const image = document.querySelector("#captcha-image");
    const id = document.querySelector("#captcha-challenge")?.value;
    return Boolean(id && image instanceof HTMLImageElement && image.complete && image.naturalWidth > 0);
  }, { timeout: 15000 });
}
function readCaptchaWithoutEcho(label) {
  if (!stdin.isTTY || typeof stdin.setRawMode !== "function") fail("captcha entry requires an interactive hidden-input terminal");
  stdout.write(`Read the five letters in captcha-${label}.png and enter them (input hidden): `);
  stdin.setRawMode(true);
  stdin.resume();
  stdin.setEncoding("utf8");
  return new Promise((resolve, reject) => {
    let value = "";
    const restore = () => { stdin.setRawMode(false); stdin.pause(); stdin.off("data", onData); };
    const onData = chunk => {
      for (const character of chunk) {
        if (character === "\u0003") { restore(); reject(new Error("captcha entry cancelled")); return; }
        if (character === "\r" || character === "\n") { restore(); stdout.write("\n"); resolve(value.trim()); return; }
        if (character === "\u007f" || character === "\b") value = value.slice(0, -1);
        else value += character;
      }
    };
    stdin.on("data", onData);
  });
}
async function solveCaptcha(page, label) {
  await waitForCaptcha(page);
  await page.screenshot({ path: path.join(screenshotDir, `captcha-${label}.png`), fullPage: true });
  const value = await readCaptchaWithoutEcho(label);
  if (!/^[a-zA-Z]{5}$/.test(value)) fail("captcha response must contain exactly five letters");
  await page.locator("#captcha-answer").fill(value);
}
async function submitAndCheckLogin(page, label, submittedPassword, expectedFailure = "") {
  await solveCaptcha(page, label);
  await page.locator("#password").fill(submittedPassword);
  const responsePromise = page.waitForNavigation({ waitUntil: "domcontentloaded", timeout: 20000 });
  await page.locator("#captcha-answer").press("Enter");
  const response = await responsePromise;
  if (!response) fail(`${label}: form navigation returned no response`);
  if (expectedFailure) {
    if (response.status() !== 401 || !page.url().endsWith("/login")) fail(`${label}: expected a rejected login form`);
    if (!(await page.getByText(expectedFailure, { exact: false }).isVisible())) fail(`${label}: expected the documented field error`);
    if ((await page.locator("#username").inputValue()) !== username) fail(`${label}: username was not preserved`);
    if ((await page.locator("#password").inputValue()) !== "") fail(`${label}: password was echoed back`);
    return;
  }
  if (page.url().endsWith("/login")) fail(`${label}: valid login did not enter the panel`);
  const session = await page.evaluate(async () => {
    const response = await fetch("/api/v8/session", { credentials: "same-origin", cache: "no-store" });
    return { status: response.status, body: await response.json().catch(() => ({})) };
  });
  if (session.status !== 200) fail(`${label}: authenticated session did not reach V8 API`);
}

await fs.mkdir(screenshotDir, { recursive: true });
const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, colorScheme: "light", reducedMotion: "reduce" });
const page = await context.newPage();
try {
  const readyResponse = await page.request.get(`${base}/ready`, { timeout: 10000 });
  if (!readyResponse.ok()) fail(`ready check failed: HTTP ${readyResponse.status()}`);
  const ready = await readyResponse.json();
  if (expectedCommit && ready.commit !== expectedCommit) fail("runtime commit does not match the requested candidate");
  if (expectedVersion && ready.version !== expectedVersion) fail("runtime version does not match the requested candidate");
  note("runtime identity", "PASS");

  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 20000 });
  await waitForCaptcha(page);
  for (const [selector, expected] of [["#username", "username"], ["#password", "current-password"]]) {
    if (await page.locator(selector).getAttribute("autocomplete") !== expected) fail("login autocomplete contract is missing");
  }
  if ((await page.locator("#password").inputValue()) !== "") fail("password was pre-filled in a fresh login page");
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) fail("desktop login page has horizontal overflow");
  if (await page.locator("a").count()) fail("login page contains a non-functional link");
  await page.screenshot({ path: path.join(screenshotDir, "login-desktop-light.png"), fullPage: true });
  note("desktop light layout and image challenge", "PASS");
  await page.keyboard.press("Tab");
  if (await page.evaluate(() => document.activeElement?.id) !== "username") fail("keyboard tab order does not start at username");
  note("keyboard focus order", "PASS");

  await page.locator("#password").fill(password);
  await page.locator("#password-toggle").click();
  if (await page.locator("#password").getAttribute("type") !== "text") fail("password reveal control did not work");
  await page.locator("#password-toggle").click();
  if (await page.locator("#password").getAttribute("type") !== "password") fail("password hide control did not work");
  await page.locator("#password").fill("");
  note("password visibility control", "PASS");

  const firstChallenge = await page.locator("#captcha-challenge").inputValue();
  await page.getByRole("button", { name: "刷新验证码" }).click();
  await page.waitForFunction(previous => document.querySelector("#captcha-challenge")?.value !== previous, firstChallenge, { timeout: 10000 });
  await waitForCaptcha(page);
  note("captcha refresh and image replacement", "PASS");

  await page.locator("#username").fill(username);
  await page.locator("#password").fill(password);
  const badCaptchaNavigation = page.waitForNavigation({ waitUntil: "domcontentloaded", timeout: 15000 });
  await page.locator("#captcha-answer").evaluate(input => { input.value = "ABCD"; input.form.submit(); });
  const badCaptchaResponse = await badCaptchaNavigation;
  if (badCaptchaResponse?.status() !== 401 || !page.url().endsWith("/login") || !(await page.locator("#captcha-error").innerText()).includes("验证码错误")) fail("malformed captcha was not rejected with field feedback");
  if ((await page.locator("#username").inputValue()) !== username || (await page.locator("#password").inputValue()) !== "") fail("failed captcha did not preserve only the username");
  await page.screenshot({ path: path.join(screenshotDir, "login-captcha-error.png"), fullPage: true });
  note("invalid captcha feedback and refresh", "PASS");

  await page.locator("#username").fill(username);
  await submitAndCheckLogin(page, "credential-error", "invalid-password", "用户名或密码错误");
  await page.screenshot({ path: path.join(screenshotDir, "login-credentials-error.png"), fullPage: true });
  note("wrong credentials feedback", "PASS");

  await submitAndCheckLogin(page, "normal-login", password);
  await page.waitForTimeout(1200);
  await page.screenshot({ path: path.join(screenshotDir, "workbench-after-login.png"), fullPage: true });
  note("normal login and authenticated V8 session", "PASS");

  await page.goto(`${base}/logout`, { waitUntil: "domcontentloaded", timeout: 15000 });
  if (!page.url().endsWith("/login")) fail("logout did not return to login");
  await waitForCaptcha(page);
  note("logout", "PASS");
  await submitAndCheckLogin(page, "login-after-logout", password);
  note("login after logout", "PASS");

  await page.goto(`${base}/logout`, { waitUntil: "domcontentloaded", timeout: 15000 });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto(`${base}/login`, { waitUntil: "domcontentloaded", timeout: 15000 });
  await waitForCaptcha(page);
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) fail("mobile dark login page has horizontal overflow");
  if (await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--surface").trim()) !== "#141e2d") fail("dark color scheme was not applied");
  await page.screenshot({ path: path.join(screenshotDir, "login-mobile-dark.png"), fullPage: true });
  note("mobile dark layout", "PASS");
  note("screenshots", path.relative(process.cwd(), screenshotDir));
} finally {
  await browser.close();
}
