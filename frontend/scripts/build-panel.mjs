import { cpSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const repositoryRoot = path.resolve(frontendDir, "..");
const destination = path.join(repositoryRoot, "web", "static", "react");

// Panel staging consumes the one production build produced by `npm run
// build`. Keeping compilation out of this script avoids running Vite twice
// in Integration/Full gates and makes a missing build an explicit failure.
mkdirSync(destination, { recursive: true });
const distRoot = path.join(frontendDir, "dist");
const distAssets = path.join(distRoot, "assets");
const destinationAssets = path.join(destination, "assets");
if (path.basename(destination) !== "react" || path.basename(path.dirname(destination)) !== "static") {
  throw new Error(`refusing to clean unexpected panel asset destination: ${destination}`);
}
try {
  readdirSync(distAssets);
} catch {
  throw new Error("frontend/dist is missing; run npm run build once before npm run build:panel");
}
// The destination is a generated staging tree. Cleaning only this directory
// prevents old hash files from surviving a later build while leaving every
// source/static directory outside the panel bundle untouched.
rmSync(destinationAssets, { recursive: true, force: true });
const currentAssets = [];
function collectAssets(directory, prefix = "") {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const relative = path.join(prefix, entry.name);
    if (entry.isDirectory()) collectAssets(path.join(directory, entry.name), relative);
    else currentAssets.push(relative);
  }
}
collectAssets(distAssets);
// npm on Windows may emit CRLF in dist/index.html. Normalize the embedded
// resource so generated output is stable across hosts and diff/manifest gates
// do not report line-ending-only changes on every build.
const panelIndex = readFileSync(path.join(distRoot, "index.html"), "utf8").replaceAll("\r\n", "\n");
if (!panelIndex.includes("/static/react/")) {
  throw new Error("frontend/dist was built with an invalid asset base; expected /static/react/");
}
writeFileSync(path.join(destination, "index.html"), panelIndex, "utf8");
for (const asset of currentAssets) {
  const source = path.join(distAssets, asset);
  // The release dist directory is Vite-clean and therefore contains only the
  // current build. Stable output names prevent future hash accumulation in
  // the long-lived embedded directory; existing candidates are reported by
  // check-panel-assets.mjs for an explicit audited cleanup.
  const target = path.join(destinationAssets, asset);
  mkdirSync(path.dirname(target), { recursive: true });
  if (/\.(?:css|html|js|map)$/i.test(asset)) {
    // Keep generated text stable across Vite/OS combinations. Vite can leave
    // spaces on otherwise empty lines in a bundle; they change the manifest
    // hash without changing runtime behaviour and caused needless dirty builds.
    const text = readFileSync(source, "utf8")
      .replaceAll("\r\n", "\n")
      .replace(/^[ \t]+$/gm, "");
    writeFileSync(target, text, "utf8");
  } else {
    cpSync(source, target, { recursive: true });
  }
}
// Files from frontend/public are addressed by name, not through the assets
// reference graph, so they live beside assets/.
const destinationFlags = path.join(destination, "flags");
rmSync(destinationFlags, { recursive: true, force: true });
cpSync(path.join(distRoot, "flags"), destinationFlags, { recursive: true });
console.log(`Panel assets copied to ${destination}`);
