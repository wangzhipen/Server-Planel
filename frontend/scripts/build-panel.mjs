import { execFileSync } from "node:child_process";
import { cpSync, mkdirSync } from "node:fs";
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
cpSync(path.join(frontendDir, "dist", "index.html"), path.join(destination, "index.html"));
cpSync(path.join(frontendDir, "dist", "assets"), path.join(destination, "assets"), { recursive: true });
console.log(`Panel assets copied to ${destination}`);
