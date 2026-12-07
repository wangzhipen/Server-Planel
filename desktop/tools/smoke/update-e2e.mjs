#!/usr/bin/env node
// End-to-end test of the client's automatic update on Windows.
//
// Builds two client versions and a release that cannot start, all signed with
// a throwaway update key, and drives a real client through what a user's
// machine does:
//
//   1. 90.0.1 finds 90.0.2 on its panel, the user takes it, the download is
//      cut halfway and resumes, the file is verified, swapped in and started,
//      and the new version proves itself, keeping 90.0.1 to go back to.
//   2. The panel then requires 90.0.3, which ends at once: the client takes
//      it back by itself, starts 90.0.2 again and removes the bad file.
//   3. 90.0.3 is not taken again by itself, though the panel still requires it.
//
// Run from desktop/ after build.sh (the interface archive ui/app.zip must
// exist). The update key file is swapped for the test key only while the
// test versions are built, and always put back.
//
//   node tools/smoke/update-e2e.mjs [--report out.json]

import { spawn, execFileSync } from "node:child_process";
import { createHash, generateKeyPairSync, sign } from "node:crypto";
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { connect, fakePanel, freePort, pageTarget, waitFor } from "./smoke.mjs";

const reportIndex = process.argv.indexOf("--report");
const reportPath = reportIndex > 0 ? process.argv[reportIndex + 1] : "";
const results = { checks: [], failed: false };
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

function record(name, ok, detail = "") {
  results.checks.push({ name, ok, detail });
  if (!ok) results.failed = true;
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? "  " + detail : ""}`);
}

const digest = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");

async function until(test, timeoutMs, everyMs = 300) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      if (await test()) return true;
    } catch { /* not there yet */ }
    await sleep(everyMs);
  }
  return false;
}

// ---- the test releases ---------------------------------------------------

const keyFile = "update_public_key.txt";

function buildReleases(root) {
  const { publicKey, privateKey } = generateKeyPairSync("ed25519");
  const raw = Buffer.from(publicKey.export({ format: "jwk" }).x, "base64url");
  const original = readFileSync(keyFile);
  const env = { ...process.env, CGO_ENABLED: "0" };
  const build = (version, out) => execFileSync("go", ["build", "-trimpath", "-ldflags", `-s -w -H=windowsgui -X main.Version=${version}`, "-o", out, "."], { env, stdio: "inherit" });
  const releases = {};
  try {
    writeFileSync(keyFile, raw.toString("base64") + "\n");
    build("90.0.1", join(root, "v1.exe"));
    build("90.0.2", join(root, "v2.exe"));
  } finally {
    writeFileSync(keyFile, original);
  }
  execFileSync("go", ["build", "-o", join(root, "bad.exe"), "./tools/smoke/badclient"], { env, stdio: "inherit" });
  const offer = (version, path) => {
    const bytes = readFileSync(path);
    const sha256 = createHash("sha256").update(bytes).digest("hex");
    const message = Buffer.from(`server-panel-desktop-update\n${version}\n${sha256}\n`);
    return { version, bytes, sha256, signature: sign(null, message, privateKey).toString("base64") };
  };
  releases.v1 = join(root, "v1.exe");
  releases.v2 = offer("90.0.2", join(root, "v2.exe"));
  releases.bad = offer("90.0.3", join(root, "bad.exe"));
  return releases;
}

// ---- the panel's update files ----------------------------------------------

function updateFiles() {
  const files = { offer: null, minClient: "", cutNext: false, gets: [] };
  files.handle = (request, response, url) => {
    const json = (body) => { response.writeHead(200, { "Content-Type": "application/json" }); response.end(JSON.stringify(body)); return true; };
    if (url.pathname === "/desktop/update.json") {
      const offer = files.offer;
      return json(offer ? { version: offer.version, size: offer.bytes.length, sha256: offer.sha256, signature: offer.signature } : { version: "0.0.1", size: 1, sha256: "", signature: "" });
    }
    if (url.pathname === "/desktop/compat.json") return json({ minClient: files.minClient });
    if (url.pathname === "/desktop/changelog.json") return json([]);
    if (url.pathname === "/desktop/ServerPanel.exe" && files.offer) {
      const bytes = files.offer.bytes;
      const range = /^bytes=(\d+)-$/.exec(request.headers.range || "");
      const start = range ? Number(range[1]) : 0;
      files.gets.push({ version: files.offer.version, start });
      const body = bytes.subarray(start);
      response.writeHead(range ? 206 : 200, {
        "Content-Type": "application/octet-stream",
        "Content-Length": String(body.length),
        ...(range ? { "Content-Range": `bytes ${start}-${bytes.length - 1}/${bytes.length}` } : {}),
      });
      if (files.cutNext) {
        // The connection drops halfway, as on a network change or sleep.
        files.cutNext = false;
        response.write(body.subarray(0, Math.floor(body.length / 2)), () => setTimeout(() => request.socket.destroy(), 200));
        return true;
      }
      response.end(body);
      return true;
    }
    return false;
  };
  return files;
}

// ---- the client --------------------------------------------------------------

function stopAll() {
  try {
    execFileSync("taskkill", ["/IM", "ServerPanel.exe", "/T", "/F"], { stdio: "ignore" });
  } catch { /* none left */ }
}

// appPage connects to the client's own interface once it is up: only its pages
// may speak to the program, and the window may still be loading or moving.
async function appPage(debugPort, deadline) {
  while (Date.now() < deadline) {
    let page = null;
    try {
      page = await connect(await pageTarget(debugPort, Math.min(deadline, Date.now() + 10_000)));
      if (await page.evaluate("!!document.querySelector('[role=tablist]') && !!window.chrome?.webview")) return page;
    } catch { /* not up yet */ }
    page?.close();
    await sleep(500);
  }
  throw new Error("the client's interface did not come up");
}

// signIn signs in to the fake panel, as a person would, and waits for the tabs.
async function signIn(debugPort) {
  const page = await connect(await pageTarget(debugPort, Date.now() + 60_000));
  try {
    const shown = await waitFor(page, "!!document.querySelector('input[name=username]') || !!document.querySelector('[role=tablist]')", 30_000);
    if (shown && await page.evaluate("!!document.querySelector('input[name=username]')")) {
      await page.evaluate(`(() => {
        const set = (name, value) => { const input = document.querySelector('input[name=' + name + ']'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, value); input.dispatchEvent(new Event('input', { bubbles: true })); };
        set('username', 'ci'); set('password', 'ci-update');
        return true;
      })()`);
      await sleep(200);
      await page.evaluate("document.querySelector('button[type=submit]').click(), true");
    }
  } finally {
    page.close();
  }
  (await appPage(debugPort, Date.now() + 60_000)).close();
}

async function post(debugPort, message) {
  const deadline = Date.now() + 60_000;
  while (Date.now() < deadline) {
    const page = await appPage(debugPort, deadline);
    try {
      if (await page.evaluate(`(window.chrome.webview.postMessage(${JSON.stringify(JSON.stringify(message))}), true)`) === true) return true;
    } finally {
      page.close();
    }
    await sleep(500);
  }
  throw new Error(`could not send ${message.t} to the client`);
}

// updateState waits for the client to tell its page the update state, asking
// it to check again so the state is told even if it was reached already.
async function updateState(debugPort, wanted, timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const page = await appPage(debugPort, deadline);
    try {
      const seen = await page.evaluate(`new Promise((done) => {
        const previous = window.__spNative;
        const finish = (value) => { window.__spNative = previous; done(value); };
        window.__spNative = (event) => { previous?.(event); if (event.t === "state" && event.update?.state === ${JSON.stringify(wanted)}) finish(true); };
        window.chrome.webview.postMessage(JSON.stringify({ t: "checkUpdate" }));
        setTimeout(() => finish(false), 10000);
      })`);
      if (seen === true) return true;
    } finally {
      page.close();
    }
  }
  return false;
}

async function main() {
  const root = mkdtempSync(join(tmpdir(), "sp-update-"));
  const files = updateFiles();
  const panel = fakePanel(files.handle);
  try {
    const releases = buildReleases(root);
    const appDir = join(root, "app");
    const dataDir = join(root, "data");
    mkdirSync(appDir, { recursive: true });
    mkdirSync(dataDir, { recursive: true });
    const exe = join(appDir, "ServerPanel.exe");
    copyFileSync(releases.v1, exe);
    const v1 = digest(releases.v1);
    const panelPort = await panel.start();
    writeFileSync(join(dataDir, "config.json"), JSON.stringify({
      panels: [{ id: "ci", name: "CI panel", url: `http://127.0.0.1:${panelPort}` }],
      current: "ci", closeAction: "quit", notify: false, lang: "en-US",
    }));
    const log = () => (existsSync(join(dataDir, "desktop.log")) ? readFileSync(join(dataDir, "desktop.log"), "utf8") : "");
    const config = () => JSON.parse(readFileSync(join(dataDir, "config.json"), "utf8"));
    const starts = (version) => log().split("\n").filter((line) => line.endsWith(`start ${version}`)).length;
    const debugPort = await freePort();
    files.offer = releases.v2;
    spawn(exe, ["--portable", `--data-dir=${dataDir}`, `--debug-port=${debugPort}`], { stdio: "ignore" });
    await signIn(debugPort);

    // 1. A normal update, with a download that is cut and resumed.
    const offered = await updateState(debugPort, "available", 60_000);
    record("90.0.1 finds 90.0.2 on its panel", offered);
    if (!offered) throw new Error("no update was offered");
    files.cutNext = true;
    await post(debugPort, { t: "downloadUpdate" });
    const cut = await until(() => /update download:/.test(log()), 60_000);
    record("a download cut halfway is reported as failed", cut);
    await post(debugPort, { t: "downloadUpdate" });
    const resumed = await until(() => files.gets.some((get) => get.start > 0), 60_000);
    record("the next download resumes where the cut one stopped", resumed, JSON.stringify(files.gets));
    const proved = await until(() => /update 90\.0\.2 is running/.test(log()) && starts("90.0.2") === 1, 120_000);
    record("swaps in 90.0.2, starts it and sees it come up", proved);
    record("the program file is now 90.0.2", existsSync(exe) && digest(exe) === releases.v2.sha256);
    const kept = await until(() => existsSync(exe + ".prev") && digest(exe + ".prev") === v1, 30_000);
    record("keeps 90.0.1 to go back to by hand", kept);
    record("remembers the version before", config().prevVersion === "90.0.1", String(config().prevVersion));
    record("leaves no staged or old files behind", !existsSync(exe + ".new") && !existsSync(exe + ".old") && !existsSync(join(dataDir, "update-pending")));

    // 2. A required version that cannot start is taken back by itself.
    await signIn(debugPort);
    files.offer = releases.bad;
    files.minClient = "90.0.3";
    await post(debugPort, { t: "checkUpdate" });
    const ended = await until(() => /update 90\.0\.3 ended before showing its interface/.test(log()), 120_000);
    record("sees that 90.0.3 ended before showing its interface", ended);
    const back = await until(() => starts("90.0.2") === 2, 60_000);
    record("goes back to 90.0.2 and starts it again", back);
    record("the program file is 90.0.2 again", existsSync(exe) && digest(exe) === releases.v2.sha256);
    // The version that could not start is set aside, then removed once 90.0.2 is up again.
    const cleared = await until(() => !existsSync(exe + ".bad"), 30_000);
    record("removes the version that could not start", cleared);
    record("skips 90.0.3 from now on", config().skipVersion === "90.0.3", String(config().skipVersion));
    record("leaves no update waiting to prove itself", !existsSync(join(dataDir, "update-pending")));
    const window = await signIn(debugPort).then(() => true, () => false);
    record("90.0.2 shows its window again", window);

    // 3. The version taken back is not fetched again by itself, even while the
    // panel still requires it: that would restart the client every few minutes.
    const before = files.gets.length;
    await post(debugPort, { t: "checkUpdate" });
    await sleep(15_000);
    record("does not take 90.0.3 again by itself", files.gets.length === before, `${files.gets.length - before} new downloads`);
  } catch (error) {
    record("update run", false, String(error?.message || error));
  } finally {
    stopAll();
    await panel.stop();
    if (results.failed) {
      try { console.log(readFileSync(join(root, "data", "desktop.log"), "utf8")); } catch { /* no log */ }
    }
    await sleep(1000);
    try { rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 }); } catch { /* WebView2 may still hold files */ }
  }
  if (reportPath) writeFileSync(reportPath, JSON.stringify(results, null, 2));
  process.exit(results.failed ? 1 : 0);
}

void main();
