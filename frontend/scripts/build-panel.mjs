import { execFileSync } from "node:child_process";
import { cpSync, mkdirSync, readdirSync, rmSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const repositoryRoot = path.resolve(frontendDir, "..");
const destination = path.join(repositoryRoot, "web", "static", "react");
const command = process.platform === "win32" ? (process.env.ComSpec || "cmd.exe") : "npm";
const commandArgs = process.platform === "win32" ? ["/d", "/s", "/c", "npm run build"] : ["run", "build"];

// The panel serves React below /static/react. Keep the release build's
// generated asset URLs aligned with that mount point even when a developer
// runs the command without remembering VITE_ASSET_BASE.
execFileSync(command, commandArgs, {
  cwd: frontendDir,
  stdio: "inherit",
  env: { ...process.env, VITE_ASSET_BASE: process.env.VITE_ASSET_BASE || "/static/react/" },
});

mkdirSync(destination, { recursive: true });
const distRoot = path.join(frontendDir, "dist");
const distAssets = path.join(distRoot, "assets");
const destinationAssets = path.join(destination, "assets");
if (path.basename(destination) !== "react" || path.basename(path.dirname(destination)) !== "static") {
  throw new Error(`refusing to clean unexpected panel asset destination: ${destination}`);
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
cpSync(path.join(distRoot, "index.html"), path.join(destination, "index.html"));
for (const asset of currentAssets) {
  const source = path.join(distAssets, asset);
  // The release dist directory is Vite-clean and therefore contains only the
  // current build. Stable output names prevent future hash accumulation in
  // the long-lived embedded directory; existing candidates are reported by
  // check-panel-assets.mjs for an explicit audited cleanup.
  cpSync(source, path.join(destinationAssets, asset), { recursive: true });
}
console.log(`Panel assets copied to ${destination}`);
