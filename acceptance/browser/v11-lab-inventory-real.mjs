import fs from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(require.resolve("playwright", { paths: [path.resolve("frontend")] }));
const baseURL = (process.env.PANEL_ACCEPTANCE_BASE_URL || "http://192.168.64.125:3000").replace(/\/$/, "");
const credentialPath = process.env.PANEL_ACCEPTANCE_CREDENTIAL_FILE || path.join(process.env.LOCALAPPDATA || "", "Temp", "v11_acceptance_admin.txt");
const credentials = (await fs.readFile(credentialPath, "utf8")).split(/\r?\n/).map((value) => value.trim()).filter(Boolean);
if (credentials.length < 2) throw new Error("acceptance administrator credentials are unavailable");

const browser = await chromium.launch({ headless: true, executablePath: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe" });
const page = await browser.newPage({ ignoreHTTPSErrors: true });
async function api(pathname) {
  return page.evaluate(async (url) => {
    const response = await fetch(url, { credentials: "include", cache: "no-store" });
    return { status: response.status, body: await response.json().catch(() => ({})) };
  }, pathname);
}

try {
  await page.goto(`${baseURL}/login`, { waitUntil: "domcontentloaded", timeout: 20_000 });
  await page.locator('input[name="username"], input[autocomplete="username"], input[type="email"], input:not([type])').first().fill(credentials[0]);
  const password = page.locator('input[type="password"]').first();
  await password.fill(credentials[1]);
  await page.locator('button[type="submit"], button').filter({ hasText: /sign in|login|登录|登陆/i }).first().click();
  if (await password.isVisible().catch(() => false)) throw new Error("acceptance administrator login was rejected");
  const [hosts, credentialList, currentUser, connectorList, tools, modules] = await Promise.all([
    api("/api/v8/hosts"),
    api("/api/v8/credentials"),
    api("/api/v8/session"),
    api("/api/v8/mcp/connectors"),
    api("/api/v8/mcp/tools"),
    api("/api/v8/runtime/modules"),
  ]);
  if (hosts.status !== 200 || hosts.body?.success !== true) throw new Error(`host inventory failed: HTTP ${hosts.status}`);
  const hostItems = hosts.body.hosts || hosts.body.items || [];
  const safeHosts = hostItems.map((host) => ({
    id: host.id,
    name: host.name,
    address: host.address,
    connectionMode: host.connectionMode,
    enabled: host.enabled,
  }));
  const credentialItems = credentialList.status === 200 ? (credentialList.body.credentials || credentialList.body.items || []) : [];
  const safeCredentials = credentialItems.map((credential) => ({
    id: credential.id,
    displayName: credential.displayName,
    configured: credential.configured,
  }));
  const hostRuntime = {};
  for (const host of hostItems) {
    const [capabilities, docker] = await Promise.all([
      api(`/api/v8/hosts/${encodeURIComponent(host.id)}/capabilities`),
      api(`/api/v8/hosts/${encodeURIComponent(host.id)}/docker`),
    ]);
    const moduleReadiness = await api(`/api/v8/runtime/modules?hostId=${encodeURIComponent(host.id)}`);
    hostRuntime[host.id] = {
      capabilitiesStatus: capabilities.status,
      agent: {
        version: capabilities.body?.agent?.version,
        status: capabilities.body?.agent?.status,
        lastHeartbeat: capabilities.body?.agent?.lastHeartbeat,
      },
      supportedCapabilities: (capabilities.body?.capabilityMatrix || []).filter((item) => item.status === "SUPPORTED").map((item) => item.name),
      dockerStatus: docker.status,
      dockerReadiness: (moduleReadiness.body?.modules || [])
        .filter((module) => ["docker", "compose"].includes(String(module.module || "").toLowerCase()))
        .map((module) => ({ module: module.module, status: module.status, reason: module.reason || "", executionReady: module.executionReady })),
      docker: docker.body?.snapshot?.host || docker.body?.host,
      containerCount: (docker.body?.snapshot?.containers || docker.body?.containers || []).length,
      imageCount: (docker.body?.snapshot?.images || docker.body?.images || []).length,
    };
  }
  console.log(JSON.stringify({
    userRole: currentUser.body?.user?.role || "unknown",
    hosts: safeHosts,
    credentials: safeCredentials,
    credentialStatus: credentialList.status,
    dockerConnector: (connectorList.body?.connectors || []).filter((connector) => ["docker", "v8-operations"].includes(String(connector.id).toLowerCase())),
    dockerTools: (tools.body?.tools || []).filter((tool) => String(tool.name || "").startsWith("docker.")).map((tool) => ({ name: tool.name, status: tool.status, enabled: tool.enabled })),
    dockerReadiness: (modules.body?.modules || []).filter((module) => ["docker", "compose"].includes(String(module.module || "").toLowerCase())),
    hostRuntime,
  }, null, 2));
} finally {
  await browser.close();
}
