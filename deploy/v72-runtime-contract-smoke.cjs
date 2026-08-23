/*
 * Keeps one authenticated page open while a release is switched. It records
 * runtime identity changes, automatic reloads, and the post-reload manifest.
 * Start it before an atomic upgrade with PANEL_RUNTIME_WAIT_MS set long enough
 * for the deployment to finish.
 */
const { chromium } = require('playwright');

const baseURL = (process.env.PANEL_URL || 'http://111.230.247.203:8080').replace(/\/$/, '');
const username = process.env.PANEL_USER || 'admin';
const password = process.env.PANEL_PASSWORD;
const waitMs = Number(process.env.PANEL_RUNTIME_WAIT_MS || 90000);
if (!password) throw new Error('PANEL_PASSWORD is required');

(async () => {
  const browser = await chromium.launch({ headless: true, args: ['--proxy-server=direct://', '--proxy-bypass-list=*'] });
  const page = await browser.newPage();
  const events = [];
  let navigations = 0;
  page.on('framenavigated', (frame) => { if (frame === page.mainFrame()) navigations += 1; });
  page.on('pageerror', (error) => events.push({ type: 'pageerror', message: error.message }));
  await page.goto(`${baseURL}/login`, { waitUntil: 'domcontentloaded', timeout: 30000 });
  await page.locator('input[name="username"]').fill(username);
  await page.locator('input[name="password"]').fill(password);
  await page.locator('button[type="submit"]').click();
  await page.waitForURL(/\/servers/, { timeout: 30000 });
  await page.evaluate(() => {
    globalThis.__v72RuntimeEvents = [];
    globalThis.addEventListener('serverpanel:runtime-changed', (event) => globalThis.__v72RuntimeEvents.push({ type: 'runtime-changed', detail: event.detail }));
    globalThis.addEventListener('serverpanel:contract-mismatch', (event) => globalThis.__v72RuntimeEvents.push({ type: 'contract-mismatch', detail: event.detail }));
  });
  const before = await page.evaluate(async () => ({
    meta: (await (await fetch('/api/v7/runtime', { credentials: 'same-origin', cache: 'no-store' })).json()).runtime,
    manifest: await (await fetch('/static/frontend-manifest.json', { cache: 'no-store' })).json(),
  }));
  await page.waitForTimeout(waitMs);
  const after = await page.evaluate(async () => ({
    events: globalThis.__v72RuntimeEvents || [],
    meta: (await (await fetch('/api/v7/runtime', { credentials: 'same-origin', cache: 'no-store' })).json()).runtime,
    manifest: await (await fetch('/static/frontend-manifest.json', { cache: 'no-store' })).json(),
  }));
  const result = { before, after, navigations, url: page.url(), pageErrors: events };
  console.log(JSON.stringify(result, null, 2));
  await browser.close();
  if (events.length || after.meta.buildCommit === before.meta.buildCommit || navigations < 2) process.exitCode = 1;
})().catch((error) => {
  console.error(`RUNTIME_CONTRACT_SMOKE_FAILED: ${error.message}`);
  process.exitCode = 1;
});
