#!/usr/bin/env node
// UI rules for new code (delivery plan 0.6). Pages must use the shared
// components instead of:
//   native-control  a native <select>, <input> or <button> outside components/ui
//   font-size       an arbitrary font size such as text-[11px]
//   hex-color       a hex colour (#1f2937); use the theme tokens (the terminal's
//                   palettes and colours kept as data are the exception)
//   hand-tabs      a hand-made role="tablist" in a page; use TabBar or ModuleTabs
//   raw-table      a plain <table> in a page; use DataTable or Table
//   hand-loader    a centred spinner of its own; use LoadingState or QueryState
//   window-confirm  window.confirm / confirm(); use useConfirm
//   hand-empty-row  a "nothing here" row made by hand in a table; use DataTable
//                   or QueryState, which give the one empty look
//   hand-list       a Table with its own search box beside it; a list that is
//                   searched is a DataTable (search, filters, phone cards)
// Existing code is listed in ui-lint-baseline.json with its count per file
// and rule. A file may go down but never up, and new files start at zero. The
// baseline is the migration's progress list (stage 3 empties it).
//
//   node scripts/ui-lint.mjs            check
//   node scripts/ui-lint.mjs --update   rewrite the baseline (only to lower it)
import { readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const src = join(root, "src");
const baselinePath = join(root, "scripts", "ui-lint-baseline.json");

const hexFiles = new Set(["lib/preferences.ts", "lib/preferences-catalog.ts", "lib/terminal-prefs.ts", "lib/os-brands.ts", "lib/color-values.ts"]);

const rules = {
  "native-control": { test: (file) => !file.startsWith("components/ui/"), pattern: /<(select|input|button)[\s>/]/g },
  "font-size": { pattern: /\btext-\[\d+(\.\d+)?(px|rem|em)\]/g },
  // Colours are literal in these files only: the colour themes (they make the
  // CSS variables), the terminal's palettes (xterm.js paints on a canvas and
  // takes hex values), operating systems' brand colours, and colours that are
  // data or leave the app (a tag's colour, exported images and reports).
  "hex-color": { test: (file) => !hexFiles.has(file), pattern: /["'`(\s:,]#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{3})(?![0-9a-zA-Z_-])/g },
  // Only the browser dialog: useConfirm() also hands back a function named confirm.
  // Tab rows are TabBar (a card or dialog) or ModuleTabs (a page). The AI page's
  // conversation tabs close and scroll like browser tabs: not a view switch.
  "hand-tabs": { test: (file) => file.startsWith("pages/") && file !== "pages/ai/conversation-tabs.tsx", pattern: /role="tablist"/g },
  // A list is DataTable; a small table in a card is Table. The security
  // report writes an HTML file of its own.
  "raw-table": { test: (file) => file.startsWith("pages/") && file !== "pages/security-report.tsx", pattern: /<table/g },
  "hand-loader": { test: (file) => file.startsWith("pages/") || file.startsWith("components/"), pattern: /<Loader2 className="(?:mx-auto|m-\d)/g },
  "window-confirm": { pattern: /\b(?:window|globalThis)\.confirm\(/g },
  "hand-empty-row": { test: (file) => file.startsWith("pages/"), pattern: /<TableCell colSpan=\{\d+\}[^>]*text-center/g },
  "hand-list": {
    test: (file) => file.startsWith("pages/"),
    // Counted per table, only in files that also draw a search box of their own.
    count: (code) => (/<Input\b(?:(?!<\w)[\s\S]){0,500}?placeholder=\{[^}]*(?:搜索|筛选|Search|Filter)/.test(code) ? code.match(/<Table[\s>]/g)?.length ?? 0 : 0),
  },
};

function walk(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) walk(path, out);
    else if (/\.(tsx|ts)$/.test(name) && !/\.test\.tsx?$/.test(name) && !name.endsWith(".d.ts")) out.push(path);
  }
  return out;
}

// Comments are not code: drop them so a note about a rule does not trip it.
function stripComments(text) {
  return text.replace(/\/\*[\s\S]*?\*\//g, "").replace(/(^|[^:"'`\\])\/\/.*$/gm, "$1");
}

export function countViolations(file, text) {
  const counts = {};
  const code = stripComments(text);
  for (const [name, rule] of Object.entries(rules)) {
    if (rule.test && !rule.test(file)) continue;
    const found = rule.count ? rule.count(code) : code.match(rule.pattern)?.length ?? 0;
    if (found) counts[name] = found;
  }
  return counts;
}

function scan() {
  const result = {};
  for (const path of walk(src)) {
    const file = relative(src, path).replaceAll("\\", "/");
    const counts = countViolations(file, readFileSync(path, "utf8"));
    if (Object.keys(counts).length) result[file] = counts;
  }
  return Object.fromEntries(Object.entries(result).sort(([a], [b]) => a.localeCompare(b)));
}

function main() {
  const current = scan();
  if (process.argv.includes("--update")) {
    writeFileSync(baselinePath, JSON.stringify(current, null, 1) + "\n");
    const total = Object.values(current).reduce((sum, counts) => sum + Object.values(counts).reduce((a, b) => a + b, 0), 0);
    console.log(`baseline: ${Object.keys(current).length} files, ${total} exemptions`);
    return;
  }
  let baseline = {};
  try { baseline = JSON.parse(readFileSync(baselinePath, "utf8")); } catch { /* no baseline: everything is new */ }
  const problems = [];
  let lower = 0;
  for (const [file, counts] of Object.entries(current)) {
    for (const [rule, count] of Object.entries(counts)) {
      const allowed = baseline[file]?.[rule] ?? 0;
      if (count > allowed) problems.push(`${file}: ${rule} ${count} (allowed ${allowed})`);
      else if (count < allowed) lower++;
    }
  }
  for (const [file, rules] of Object.entries(baseline)) {
    for (const [rule, allowed] of Object.entries(rules)) {
      if (allowed > 0 && (current[file]?.[rule] ?? 0) === 0) lower++;
    }
  }
  if (problems.length) {
    console.error("UI rules broken (use the shared components and theme tokens; see scripts/ui-lint.mjs):");
    for (const line of problems) console.error("  " + line);
    process.exit(1);
  }
  console.log(`UI rules passed${lower ? `; ${lower} exemptions can be lowered with --update` : ""}`);
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) main();
