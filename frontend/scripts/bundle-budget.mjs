// First-load budget: the entry script, the chunks index.html preloads and the
// language dictionary main.tsx waits for before the first paint are what every
// visit downloads before any page; pages and server-messages load on demand.
// Run after a build:
//
//   node scripts/bundle-budget.mjs [dist-dir] [--desktop]
//
// Fails when the web entry script is over 195 KB, when first load for either
// zh-CN or en-US is over 520 KB (raw, minified), or when server-messages.js
// is preloaded by index.html. With --desktop, checks the desktop shell entry
// against its own budget (120 KB) instead of the web budgets.
import { existsSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

export const bundleBudget = Object.freeze({
  entryBytes: 195 * 1024,
  firstLoadBytes: 520 * 1024,
  desktopEntryBytes: 120 * 1024,
});

const args = process.argv.slice(2);
const isDesktop = args.includes("--desktop");
const distArg = args.find((arg) => !arg.startsWith("--"));
const dist = distArg || join(process.cwd(), "..", "web", "static", "react");
const htmlName = isDesktop && existsSync(join(dist, "desktop.html")) ? "desktop.html" : "index.html";
if (!existsSync(join(dist, htmlName))) {
  console.error(`bundle budget: ${join(dist, htmlName)} is missing; web/static/react is not in git, build it with bash scripts/build-bundle.sh or pass a dist directory`);
  process.exit(1);
}
const html = readFileSync(join(dist, htmlName), "utf8");
const files = [...html.matchAll(/(?:src|href)="([^"]+\.js)"/g)]
  .map((match) => match[1])
  .filter((url) => !url.startsWith("/__gateway/"));
if (!files.length) {
  console.error(`bundle budget: no scripts found in ${join(dist, htmlName)}`);
  process.exit(1);
}
const local = (url) => join(dist, url.replace(/^.*?\/assets\//, "assets/"));
const sizes = files.map((url) => ({ url, bytes: statSync(local(url)).size }));
const entry = sizes.find((item) => /\/index[^/]*\.js$/.test(item.url)) ?? sizes[0];
const kb = (bytes) => `${(bytes / 1024).toFixed(0)} KB`;
for (const item of sizes) console.log(`${kb(item.bytes).padStart(8)}  ${item.url}`);

const problems = [];
if (isDesktop) {
  console.log(`desktop entry ${kb(entry.bytes)} (budget ${kb(bundleBudget.desktopEntryBytes)})`);
  if (entry.bytes > bundleBudget.desktopEntryBytes) problems.push(`desktop entry ${kb(entry.bytes)} is over ${kb(bundleBudget.desktopEntryBytes)}`);
} else {
  const baseBytes = sizes.reduce((sum, item) => sum + item.bytes, 0);
  const preloadedServerMessages = sizes.find((item) => /server-messages[^/]*\.js$/.test(item.url));
  if (preloadedServerMessages) problems.push(`server-messages chunk ${preloadedServerMessages.url} must not be preloaded on first paint`);
  const serverMessagesPath = join(dist, "assets", "chunks", "server-messages.js");
  if (existsSync(serverMessagesPath)) {
    console.log(`${kb(statSync(serverMessagesPath).size).padStart(8)}  assets/chunks/server-messages.js (lazy, warmed after first paint)`);
  }
  const dictBudgets = [];
  for (const lang of ["zh-CN", "en-US"]) {
    const dictionaryPath = join(dist, "assets", "chunks", `${lang}.js`);
    if (!existsSync(dictionaryPath)) continue;
    const bytes = statSync(dictionaryPath).size;
    const total = baseBytes + bytes;
    dictBudgets.push({ lang, bytes, total });
    console.log(`${kb(bytes).padStart(8)}  assets/chunks/${lang}.js (dictionary, loaded before the first paint)`);
    if (total > bundleBudget.firstLoadBytes) problems.push(`${lang} first load ${kb(total)} is over ${kb(bundleBudget.firstLoadBytes)}`);
  }
  const summary = dictBudgets.map((d) => `${d.lang} ${kb(d.total)}`).join(", ") || kb(baseBytes);
  console.log(`entry ${kb(entry.bytes)} (budget ${kb(bundleBudget.entryBytes)}), first load ${summary} (budget ${kb(bundleBudget.firstLoadBytes)})`);
  if (entry.bytes > bundleBudget.entryBytes) problems.push(`entry script ${kb(entry.bytes)} is over ${kb(bundleBudget.entryBytes)}`);
}
if (problems.length) {
  console.error(`bundle budget exceeded: ${problems.join("; ")}`);
  process.exit(1);
}
