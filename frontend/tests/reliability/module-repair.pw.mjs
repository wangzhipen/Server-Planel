import { test, expect } from "@playwright/test";
import { createRequire } from "node:module";
import path from "node:path";
const require = createRequire(import.meta.url);
const { wsServer: WebSocketServer } = require(path.join(path.dirname(require.resolve("playwright-core/package.json")), "lib/utilsBundle.js"));

test("real Guacamole ignores size-only sync and waits for a rendered black frame", async ({ page }) => {
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  const server = new WebSocketServer({ host: "127.0.0.1", port: 5193 });
  let peer;
  const instruction = (...parts) => parts.map(part => `${String(part).length}.${part}`).join(",") + ";";
  server.on("connection", socket => { peer = socket; socket.send(instruction("", "12345678-1234-1234-1234-123456789012")); });
  try {
    await page.goto("/test-fixtures/rdp-frame-repair.html");
    await expect.poll(() => Boolean(peer)).toBe(true);
    peer.send(instruction("size", "0", "20", "20") + instruction("sync", "1"));
    await expect(page.locator("#connected")).toHaveText("true");
    await expect(page.locator("#frames")).toHaveText("0");
    peer.send(instruction("rect", "0", "0", "0", "20", "20") + instruction("cfill", "12", "0", "0", "0", "0", "255") + instruction("sync", "2"));
    await expect(page.locator("#frames")).toHaveText("1");
    const pixels = await page.locator("canvas").evaluateAll(canvases => canvases.filter(c => c.width && c.height).map(c => [...c.getContext("2d").getImageData(0, 0, 1, 1).data]));
    expect(pixels).toContainEqual([0, 0, 0, 255]);
    expect(errors).toEqual([]);
  } finally { for (const socket of server.clients) socket.terminate(); await new Promise(resolve => server.close(resolve)); }
});

test("real noVNC ignores resize-only updates and accepts a rendered black frame", async ({ page }) => {
  page.on("pageerror", (error) => console.log("VNC fixture error:", error.message));
  let peer, phase = 0, initialized = false;
  const server = new WebSocketServer({ host: "127.0.0.1", port: 5192 });
  server.on("connection", (socket) => {
    peer = socket;
    socket.send(Buffer.from("RFB 003.008\n"));
    socket.on("message", () => {
      if (phase === 0) socket.send(Buffer.from([1, 1]));
      if (phase === 1) socket.send(Buffer.from([0, 0, 0, 0]));
      if (phase === 2) {
        const init = Buffer.alloc(28);
        init.writeUInt16BE(2, 0); init.writeUInt16BE(2, 2);
        init[4] = 32; init[5] = 24; init[7] = 1;
        for (const offset of [8, 10, 12]) init.writeUInt16BE(255, offset);
        init[14] = 16; init[15] = 8; init.writeUInt32BE(4, 20); init.write("test", 24);
        socket.send(init); initialized = true;
      }
      phase++;
    });
  });
  try {
  await page.goto("/test-fixtures/vnc-frame-repair.html");
  await expect.poll(() => initialized).toBe(true);
  const update = (encoding, pixels = 0) => {
    const packet = Buffer.alloc(16 + pixels);
    packet.writeUInt16BE(1, 2); packet.writeUInt16BE(2, 8); packet.writeUInt16BE(2, 10); packet.writeInt32BE(encoding, 12);
    peer.send(packet);
  };
  update(-223);
  await page.waitForTimeout(200);
  await expect(page.locator("#frames")).toHaveText("0");
  update(0, 16);
  await expect(page.locator("#frames")).toHaveText("1");
  const pixel = await page.locator("canvas").evaluate((canvas) => [...canvas.getContext("2d").getImageData(0, 0, 1, 1).data]);
  expect(pixel).toEqual([0, 0, 0, 255]);
  } finally { for (const socket of server.clients) socket.terminate(); await new Promise(resolve => server.close(resolve)); }
});

const json = (route, data, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) });
async function intercept(page, handler) {
  await page.route("**/api/v8/**", async route => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/v8/auth/session") return json(route, { success: true, user: { id: "fixture", role: "admin" } });
    if (url.pathname === "/api/v8/account") return json(route, { success: true, profile: { id: "fixture", role: "admin" } });
    if (await handler(route, url)) return;
    return json(route, { success: true, user: { id: "fixture", role: "admin" }, hosts: [], response: {}, result: {} });
  });
}

test("Redis ignores a late key reply and discards drafts when changing databases", async ({ page }) => {
  let pendingA, writes = [];
  await page.addInitScript(() => localStorage.setItem("server-panel-redis:fixture", JSON.stringify({ host: "127.0.0.1", port: 6379, db: 0, container: "", credentialId: "fixture" })));
  await intercept(page, async route => {
    if (!route.request().url().endsWith("/redis")) return false;
    const data = route.request().postDataJSON();
    if (data.action === "info") await json(route, { result: { version: "7", keyspace: { db0: 2, db1: 2 } } });
    else if (data.action === "scan") await json(route, { result: { cursor: "0", keys: [{ name: "A", type: "string", ttlMs: -1 }, { name: "B", type: "string", ttlMs: -1 }] } });
    else if (data.action === "get" && data.key === "A") pendingA = () => json(route, { result: { type: "string", length: 7, value: "A-value" } });
    else if (data.action === "get") await json(route, { result: { type: "string", length: 7, value: "B-value" } });
    else { writes.push(data); await json(route, { result: {} }); }
    return true;
  });
  await page.goto("/test-fixtures/module-repair.html");
  await page.getByRole("button", { name: /^string A / }).click(); await expect.poll(() => Boolean(pendingA)).toBe(true);
  await page.getByRole("button", { name: /^string B / }).click(); await expect(page.locator("pre")).toHaveText("B-value");
  await pendingA(); await page.waitForTimeout(100); await expect(page.locator("pre")).toHaveText("B-value");
  await page.getByRole("button", { name: "编辑", exact: true }).click(); await page.locator("textarea").fill("old-db-draft");
  await page.getByRole("combobox", { name: "数据库", exact: true }).selectOption("1");
  await expect(page.locator("textarea")).toHaveCount(0); await expect(page.getByRole("button", { name: "保存", exact: true })).toHaveCount(0);
  expect(writes).toHaveLength(0);
});

test("an old table mutation cannot reload rows into a newly selected table", async ({ page }) => {
  let finishDelete, aQueries = 0;
  const columns = [{ name: "id", type: "int", primary: true }, { name: "name", type: "text" }];
  await intercept(page, async (route, url) => {
    if (!url.pathname.includes("/database/data/")) return false;
    const data = route.request().postDataJSON();
    if (url.pathname.endsWith("/tables")) await json(route, { success: true, response: { tables: ["A", "B"], total: 2 } });
    else if (url.pathname.endsWith("/query")) { if (data.table === "A") aQueries++; await json(route, { success: true, response: { columns, records: [["1", data.table + "-row"]] } }); }
    else if (url.pathname.endsWith("/delete")) finishDelete = () => json(route, { success: true, response: { affectedRows: 1 } });
    return true;
  });
  await page.goto("/test-fixtures/module-repair.html?component=database");
  await page.locator("aside").getByRole("button", { name: "A", exact: true }).click(); await expect(page.getByText("A-row", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "删除", exact: true }).click(); await page.getByRole("dialog").getByRole("button", { name: "确认", exact: true }).click();
  await expect.poll(() => Boolean(finishDelete)).toBe(true);
  await page.locator("aside").getByRole("button", { name: "B", exact: true }).click(); await expect(page.getByText("B-row", { exact: true })).toBeVisible();
  await finishDelete(); await page.waitForTimeout(150);
  await expect(page.getByText("B-row", { exact: true })).toBeVisible(); await expect(page.getByText("A-row", { exact: true })).toHaveCount(0);
  expect(aQueries).toBe(1);
});

test("certificate queries isolate hosts and retain same-host data on errors", async ({ page }) => {
  let finishA, failB = false;
  await intercept(page, async (route, url) => {
    if (!url.pathname.endsWith("/site-ssl/certs")) return false;
    if (url.searchParams.get("hostId") === "A") finishA = () => json(route, { success: true, certs: [{ hostId: "A", state: "active" }] }).catch(() => undefined);
    else await json(route, failB ? { success: false, message: "fixture failure" } : { success: true, certs: [{ hostId: "B", state: "active" }] }, failB ? 503 : 200);
    return true;
  });
  await page.goto("/test-fixtures/module-repair.html?component=certificates"); await expect.poll(() => Boolean(finishA)).toBe(true);
  await page.getByRole("button", { name: "Switch certificate host" }).click(); await expect(page.getByTestId("certs")).toHaveText("B");
  await finishA(); await expect(page.getByTestId("certs")).toHaveText("B");
  failB = true; await page.getByRole("button", { name: "Reload certificates" }).click(); await expect(page.getByRole("alert")).toBeVisible(); await expect(page.getByTestId("certs")).toHaveText("B");
});
