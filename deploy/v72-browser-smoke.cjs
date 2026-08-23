/*
 * V7.2 production browser smoke.
 * Run with a Playwright installation, for example:
 *   PANEL_USER=admin PANEL_PASSWORD=... node deploy/v72-browser-smoke.cjs
 * The script never prints credentials or response bodies.
 */
const { chromium } = require('playwright');

const baseURL = (process.env.PANEL_URL || 'http://111.230.247.203:8080').replace(/\/$/, '');
const username = process.env.PANEL_USER || 'admin';
const password = process.env.PANEL_PASSWORD;
if (!password) throw new Error('PANEL_PASSWORD is required');

const routes = [
  ['Dashboard', '/dashboard'],
  ['Servers', '/servers'],
  ['Monitoring', '/monitor'],
  ['Terminal', '/terminal'],
  ['Files', '/files'],
  ['Transfer', '/transfers'],
  ['Software', '/software'],
  ['Services', '/services'],
  ['Processes', '/processes'],
  ['Docker', '/docker'],
  ['Website', '/websites'],
  ['Database', '/database'],
  ['Cron', '/cron'],
  ['Network', '/network'],
  ['Backup', '/backups'],
  ['Logs', '/system-logs'],
  ['Task Center', '/tasks'],
];

const isExpectedNavigationAbort = (item) => item.type === 'failed'
  && (item.url.includes('/api/v7/runtime/events') || item.url.includes('/api/runtime/events'))
  && /ERR_ABORTED|aborted/i.test(item.error || '');

(async () => {
  const proxyServer = process.env.PANEL_PROXY || 'direct://';
  const browser = await chromium.launch({
    headless: true,
    args: [`--proxy-server=${proxyServer}`, '--proxy-bypass-list=*'],
  });
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
  const consoleErrors = [];
  const pageErrors = [];
  const networkErrors = [];
  page.on('console', (message) => {
    if (message.type() === 'error') consoleErrors.push(message.text());
  });
  page.on('pageerror', (error) => pageErrors.push(error.message));
  page.on('requestfailed', (request) => networkErrors.push({ type: 'failed', url: request.url(), error: request.failure()?.errorText || '' }));
  page.on('response', (response) => {
    if (response.status() >= 400) networkErrors.push({ type: 'http', status: response.status(), url: response.url() });
  });

  const results = [];
  await page.goto(`${baseURL}/login`, { waitUntil: 'domcontentloaded', timeout: 30000 });
  await page.locator('input[name="username"]').fill(username);
  await page.locator('input[name="password"]').fill(password);
  await page.locator('button[type="submit"]').click();
  await page.waitForURL(/\/servers/, { timeout: 30000 });
  results.push({ name: 'Login', status: 200, url: page.url() });

  await page.waitForFunction(() => document.querySelector('#globalHostSelector option[value]:not([value=""])'), null, { timeout: 15000 });
  const hostOptions = await page.locator('#globalHostSelector option[value]:not([value=""])').evaluateAll((options) => options.map((option) => ({ value: option.value, label: option.textContent?.trim() || '' })));
  const hostID = hostOptions[0]?.value;
  if (!hostID) throw new Error('no authorized host was rendered in the browser');
  const bootstrapState = await page.evaluate(() => ({ apiType: typeof globalThis.serverPanelApi, hasBootstrap: Boolean(globalThis.serverPanelBootstrap) }));
  if (bootstrapState.apiType !== 'object' || !bootstrapState.hasBootstrap) throw new Error('frontend runtime bootstrap did not expose serverPanelApi');
  results.push({ name: 'Frontend Runtime Bootstrap', status: 200, details: bootstrapState });
  if (hostOptions.length > 1) {
    const alternateHost = hostOptions.find((option) => option.value !== hostID);
    await page.selectOption('#globalHostSelector', alternateHost.value);
    await page.waitForLoadState('domcontentloaded');
    if (!page.url().includes(`host=${encodeURIComponent(alternateHost.value)}`)) throw new Error('host selector did not switch the active host');
    results.push({ name: 'Host Switch', status: 200, details: { from: hostID, to: alternateHost.value } });
    await page.selectOption('#globalHostSelector', hostID);
    await page.waitForLoadState('domcontentloaded');
  } else {
    results.push({ name: 'Host Switch', status: 200, details: 'single authorized host' });
  }
  const hostQuery = `?host=${encodeURIComponent(hostID)}`;
  for (const [name, route] of routes) {
    const response = await page.goto(`${baseURL}${route}${hostQuery}`, { waitUntil: 'domcontentloaded', timeout: 30000 });
    await page.waitForTimeout(700);
    const body = await page.locator('body').innerText();
    if (!response || response.status() >= 400) throw new Error(`${name} returned HTTP ${response?.status()}`);
    if (/serverPanelApi is not defined|主机列表加载失败|System initializing/i.test(body)) {
      throw new Error(`${name} rendered a frontend initialization failure`);
    }
    results.push({ name, status: response.status(), url: page.url() });
  }

  const workspaceResponse = await page.goto(`${baseURL}/hosts/${encodeURIComponent(hostID)}/overview`, { waitUntil: 'domcontentloaded', timeout: 30000 });
  await page.waitForTimeout(700);
  if (!workspaceResponse || workspaceResponse.status() >= 400 || !(await page.locator('[data-v72-host-workspace]').count())) {
    throw new Error(`Host Workspace returned HTTP ${workspaceResponse?.status()}`);
  }
  results.push({ name: 'Host Workspace', status: workspaceResponse.status(), url: page.url() });

  await page.goto(`${baseURL}/servers${hostQuery}`, { waitUntil: 'domcontentloaded', timeout: 30000 });
  await page.locator('#aiLauncher').click();
  if (!(await page.locator('#aiAssistant').isVisible())) throw new Error('AI launcher did not open the assistant');
  results.push({ name: 'AI', status: 200, url: page.url() });

  const unexpectedNetwork = networkErrors.filter((item) => !isExpectedNavigationAbort(item));
  const report = { results, consoleErrors, pageErrors, unexpectedNetwork };
  console.log(JSON.stringify(report, null, 2));
  await browser.close();
  if (consoleErrors.length || pageErrors.length || unexpectedNetwork.length) process.exitCode = 1;
})().catch(async (error) => {
  console.error(`BROWSER_SMOKE_FAILED: ${error.message}`);
  process.exitCode = 1;
});
