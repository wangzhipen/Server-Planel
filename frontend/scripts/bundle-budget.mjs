// First-load budget: the entry script, the chunks index.html preloads and the
// language dictionary main.tsx waits for before the first paint are what every
// visit downloads before any page; pages load on demand. Run after a build:
//
//   node scripts/bundle-budget.mjs [dist-dir]
//
// Fails when the entry script is over 195 KB or everything loaded first (with
// the Chinese dictionary) is over 520 KB (raw, minified). The
// entry budget leaves ~14% above its size when it was set (171 KB, r-entry
// split: dictionaries per language, API client and class helpers in their own
// preloaded chunks), so growth shows up in review instead of at the limit.
import { existsSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

export const bundleBudget = Object.freeze({ entryBytes: 195 * 1024, firstLoadBytes: 520 * 1024 });

const dist = process.argv[2] || join(process.cwd(), "..", "web", "static", "react");
if (!existsSync(join(dist, "index.html"))) {
  console.error(`bundle budget: ${join(dist, "index.html")} is missing; web/static/react is not in git, build it with bash scripts/build-bundle.sh or pass a dist directory`);
  process.exit(1);
}
const html = readFileSync(join(dist, "index.html"), "utf8");
const files = [...html.matchAll(/(?:src|href)="([^"]+\.js)"/g)].map((match) => match[1]);
if (!files.length) {
  console.error(`bundle budget: no scripts found in ${join(dist, "index.html")}`);
  process.exit(1);
}
const local = (url) => join(dist, url.replace(/^.*?\/assets\//, "assets/"));
const sizes = files.map((url) => ({ url, bytes: statSync(local(url)).size }));
const entry = sizes.find((item) => /\/index[^/]*\.js$/.test(item.url)) ?? sizes[0];
// The reader's dictionary (src/i18n/index.ts loadLanguage) is fetched before
// the first paint; count the default language's (an English reader's is a
// few KB larger and replaces it, it is not added).
const dictionaryPath = join(dist, "assets", "chunks", "zh-CN.js");
const dictionary = existsSync(dictionaryPath) ? { url: "assets/chunks/zh-CN.js", bytes: statSync(dictionaryPath).size } : undefined;
const firstLoad = sizes.reduce((sum, item) => sum + item.bytes, 0) + (dictionary?.bytes ?? 0);
const kb = (bytes) => `${(bytes / 1024).toFixed(0)} KB`;
for (const item of sizes) console.log(`${kb(item.bytes).padStart(8)}  ${item.url}`);
if (dictionary) console.log(`${kb(dictionary.bytes).padStart(8)}  ${dictionary.url} (dictionary, loaded before the first paint)`);
console.log(`entry ${kb(entry.bytes)} (budget ${kb(bundleBudget.entryBytes)}), first load ${kb(firstLoad)} (budget ${kb(bundleBudget.firstLoadBytes)})`);
const problems = [];
if (entry.bytes > bundleBudget.entryBytes) problems.push(`entry script ${kb(entry.bytes)} is over ${kb(bundleBudget.entryBytes)}`);
if (firstLoad > bundleBudget.firstLoadBytes) problems.push(`first load ${kb(firstLoad)} is over ${kb(bundleBudget.firstLoadBytes)}`);
if (problems.length) {
  console.error(`bundle budget exceeded: ${problems.join("; ")}`);
  process.exit(1);
}
