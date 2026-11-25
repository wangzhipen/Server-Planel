import { existsSync, readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const root = path.resolve(process.argv[2] || path.join(frontendDir, "..", "web", "static", "react"));
if (!existsSync(path.join(root, "index.html"))) {
  console.error(`panel assets: ${path.join(root, "index.html")} is missing; web/static/react is not in git, build it with bash scripts/build-bundle.sh or pass a bundle directory`);
  process.exit(1);
}
const index = readFileSync(path.join(root, "index.html"), "utf8");
const referenced = new Set();
for (const match of index.matchAll(/(?:src|href)="[^"]*?assets\/([^"?#]+)"/g)) {
  referenced.add(match[1]);
}
const assetsRoot = path.join(root, "assets");
const all = [];
function walk(directory, prefix = "") {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const relative = path.join(prefix, entry.name).replaceAll("\\", "/");
    if (entry.isDirectory()) walk(path.join(directory, entry.name), relative);
    else all.push(relative);
  }
}
walk(assetsRoot);
const visited = new Set();
const queue = [...referenced];
while (queue.length > 0) {
  const file = queue.shift();
  if (visited.has(file)) continue;
  visited.add(file);
  const absolute = path.join(assetsRoot, file);
  try {
    const source = readFileSync(absolute, "utf8");
    for (const match of source.matchAll(/["'](\.\/|assets\/)([^"'?#]+\.(?:js|css))/g)) {
      // Vite emits dynamic imports such as "./addon-fit.js" from a chunk
      // directory. Resolve those relative to the importing asset instead of
      // comparing only basenames, which could both report false failures and
      // hide an actually missing sibling asset.
      const dependency = match[1] === "./"
        ? path.posix.normalize(path.posix.join(path.posix.dirname(file), match[2]))
        : path.posix.normalize(match[2]);
      if (!referenced.has(dependency)) {
        referenced.add(dependency);
        queue.push(dependency);
      }
    }
  } catch {
    // Missing files are reported below and make the gate fail.
  }
}
const unreferenced = all.filter((asset) => !referenced.has(asset));
const missing = [...referenced].filter((asset) => !all.includes(asset));
console.log(JSON.stringify({ root, referenced: [...referenced].sort(), unreferenced: unreferenced.sort(), missing: missing.sort() }, null, 2));
if (missing.length > 0 || unreferenced.length > 0) process.exitCode = 1;
