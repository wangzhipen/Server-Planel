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
  navigations = 0;
  await page.evaluate(() => {
    sessionStorage.removeItem('v72-runtime-events');
    const record = (event) => {
      const events = JSON.parse(sessionStorage.getItem('v72-runtime-events') || '[]');
      events.push({ type: event.type, detail: event.detail });
      sessionStorage.setItem('v72-runtime-events', JSON.stringify(events));
    };
    globalThis.addEventListener('serverpanel:runtime-changed', record);
    globalThis.addEventListener('serverpanel:contract-mismatch', record);
  });
  const before = await page.evaluate(async () => ({
    meta: (await (await fetch('/api/v7/runtime', { credentials: 'same-origin', cache: 'no-store' })).json()).runtime,
    manifest: await (await fetch('/static/frontend-manifest.json', { cache: 'no-store' })).json(),
  }));
  await page.waitForTimeout(waitMs);
  const after = await page.evaluate(async () => ({
    events: JSON.parse(sessionStorage.getItem('v72-runtime-events') || '[]'),
    meta: (await (await fetch('/api/v7/runtime', { credentials: 'same-origin', cache: 'no-store' })).json()).runtime,
    manifest: await (await fetch('/static/frontend-manifest.json', { cache: 'no-store' })).json(),
  }));
  const result = { before, after, reloads: navigations, url: page.url(), pageErrors: events };
  console.log(JSON.stringify(result, null, 2));
  await browser.close();
  const identityChanged = after.meta.buildCommit !== before.meta.buildCommit
    || after.meta.frontendHash !== before.meta.frontendHash
    || after.meta.apiContractHash !== before.meta.apiContractHash;
  const manifestMatchesRuntime = after.manifest.buildCommit === after.meta.buildCommit
    && after.manifest.assetHash === after.meta.frontendHash
    && after.manifest.apiContractHash === after.meta.apiContractHash
    && after.manifest.featureManifestHash === after.meta.featureManifestHash;
  if (events.some((event) => event.type === 'serverpanel:contract-mismatch') || !identityChanged || !manifestMatchesRuntime || navigations < 1) process.exitCode = 1;
})().catch((error) => {
  console.error(`RUNTIME_CONTRACT_SMOKE_FAILED: ${error.message}`);
  process.exitCode = 1;
});
