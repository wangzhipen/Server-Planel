// Moves a file's inline bilingual copy into a page dictionary.
//
// Each tx("中文", "English") whose tx comes from useI18n() in the same
// component becomes t("namespace.key"), and each localize("中文", "English")
// becomes translate("namespace.key"); the texts go to
// src/i18n/pages/<file>.ts, which the file imports. Calls whose texts are not
// plain strings, or whose tx comes from somewhere else (a prop, a parameter),
// stay as they are. Run node scripts/i18n-catalog.mjs afterwards to lower the
// baseline.
//
//   node scripts/i18n-move.mjs src/pages/cron-page.tsx [more files...]
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { basename, dirname, join, relative } from "node:path";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const src = join(process.cwd(), "src");
const pagesDir = join(src, "i18n", "pages");

const literal = (node) => node && (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) ? node.text : undefined;

function camel(name) {
  return name.replace(/[-_.]+(\w)/g, (_, c) => c.toUpperCase()).replace(/^\w/, (c) => c.toLowerCase());
}

const reserved = new Set(["constructor", "prototype", "__proto__", "toString", "valueOf", "hasOwnProperty"]);
function keyFor(en, used) {
  const words = en.replace(/\{\w+\}/g, " ").replace(/[^A-Za-z0-9 ]+/g, " ").trim().split(/\s+/).filter(Boolean).slice(0, 4);
  let base = words.length ? camel(words.map((w) => w.toLowerCase()).join("-")) : "text";
  if (/^\d/.test(base)) base = `n${base}`;
  if (reserved.has(base)) base = `${base}Text`;
  let key = base;
  for (let n = 2; used.has(key); n += 1) key = `${base}${n}`;
  used.add(key);
  return key;
}

function existingNamespaces() {
  // The main dictionary is read first, so a page namespace must not share a
  // name with one of its sections.
  const names = new Set([...readFileSync(join(src, "i18n", "zh-CN.ts"), "utf8").matchAll(/^  (\w+): /gm)].map((m) => m[1]));
  for (const file of require("node:fs").readdirSync(pagesDir)) {
    const text = readFileSync(join(pagesDir, file), "utf8");
    for (const match of text.matchAll(/definePageMessages\(\s*"([^"]+)"/g)) names.add(match[1]);
  }
  return names;
}

// The useI18n() destructure that gives the tx this call uses, if any.
function i18nBinding(node) {
  for (let scope = node.parent; scope; scope = scope.parent) {
    if (!(ts.isBlock(scope) || ts.isSourceFile(scope))) continue;
    for (const statement of scope.statements) {
      if (!ts.isVariableStatement(statement)) continue;
      for (const decl of statement.declarationList.declarations) {
        if (!ts.isObjectBindingPattern(decl.name) || !decl.initializer) continue;
        const init = decl.initializer;
        if (!(ts.isCallExpression(init) && ts.isIdentifier(init.expression) && init.expression.text === "useI18n")) continue;
        const names = decl.name.elements.map((el) => (ts.isIdentifier(el.name) && !el.propertyName ? el.name.text : null));
        if (names.includes("tx")) return { pattern: decl.name, hasT: names.includes("t") };
      }
    }
    // Stop at the nearest function that declares its own tx (a parameter).
    if (ts.isFunctionLike(scope) && scope.parameters?.some((p) => p.name.getText().includes("tx"))) return null;
  }
  return null;
}

function move(file) {
  const text = readFileSync(file, "utf8");
  const sf = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, file.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  // The dictionary is named after the file, or after its folder and the file
  // when a dictionary of that name exists already.
  let stem = basename(file).replace(/\.(tsx?|mjs)$/, "");
  if (existsSync(join(pagesDir, `${stem}.ts`))) stem = `${basename(dirname(file))}-${stem}`;
  const dictFile = join(pagesDir, `${stem}.ts`);
  if (existsSync(dictFile)) return { file, skipped: `${relative(src, dictFile)} already exists` };
  let namespace = camel(stem);
  const namespaces = existingNamespaces();
  while (namespaces.has(namespace)) namespace += "Copy";

  const edits = []; // { start, end, text }
  const patterns = new Map(); // pattern node -> needs t
  const keys = new Map(); // zh\u0000en -> key
  const used = new Set();
  const zh = {};
  const en = {};
  let usesTranslate = false;
  let moved = 0;
  const keyOf = (z, e) => {
    const id = `${z}\u0000${e}`;
    if (!keys.has(id)) {
      const key = keyFor(e, used);
      keys.set(id, key);
      zh[key] = z;
      en[key] = e;
    }
    return keys.get(id);
  };
  const visit = (node) => {
    if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) && node.arguments.length >= 2) {
      const name = node.expression.text;
      const z = literal(node.arguments[0]);
      const e = literal(node.arguments[1]);
      if ((name === "tx" || name === "localize") && z !== undefined && e !== undefined && node.arguments.length <= 3) {
        let callee = null;
        if (name === "tx") {
          const binding = i18nBinding(node);
          if (binding) {
            callee = "t";
            if (!binding.hasT) patterns.set(binding.pattern, true);
          }
        } else {
          callee = "translate";
          usesTranslate = true;
        }
        if (callee) {
          ts.forEachChild(node, visit);
          const key = keyOf(z, e);
          let rest = "";
          const values = node.arguments[2];
          if (values) {
            // Calls inside the values were rewritten already: fold them in.
            const from = values.getStart(sf);
            const inner = edits.filter((edit) => edit.start >= from && edit.end <= values.getEnd()).sort((a, b) => b.start - a.start);
            let piece = text.slice(from, values.getEnd());
            for (const edit of inner) piece = piece.slice(0, edit.start - from) + edit.text + piece.slice(edit.end - from);
            for (const edit of inner) edits.splice(edits.indexOf(edit), 1);
            rest = `, ${piece}`;
          }
          edits.push({ start: node.getStart(sf), end: node.getEnd(), text: `${callee}("${namespace}.${key}"${rest})`});
          moved += 1;
          return;
        }
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
  if (!edits.length) return { file, skipped: "nothing to move" };
  for (const pattern of patterns.keys()) {
    const first = pattern.elements[0];
    edits.push({ start: first.getStart(sf), end: first.getStart(sf), text: "t, " });
  }
  let out = text;
  for (const edit of edits.sort((a, b) => b.start - a.start)) out = out.slice(0, edit.start) + edit.text + out.slice(edit.end);

  // Imports: the dictionary, and translate where localize was used.
  const imports = sf.statements.filter(ts.isImportDeclaration);
  const last = imports[imports.length - 1];
  let head = `import "@/i18n/pages/${stem}";\n`;
  if (usesTranslate) {
    const i18nImport = imports.find((d) => d.moduleSpecifier.text === "@/i18n" && d.importClause?.namedBindings && ts.isNamedImports(d.importClause.namedBindings));
    const has = i18nImport?.importClause.namedBindings.elements.some((el) => el.name.text === "translate");
    if (!has) head += `import { translate } from "@/i18n";\n`;
  }
  const lastText = last ? last.getText(sf) : "";
  const at = last ? out.indexOf("\n", out.indexOf(lastText) + lastText.length) + 1 : 0;
  out = out.slice(0, at) + head + out.slice(at);

  const body = (dict) => Object.entries(dict).map(([k, v]) => `    ${k}: ${JSON.stringify(v)},`).join("\n");
  const dict = `// Copy for ${relative(src, file).replace(/\\/g, "/")}, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "${namespace}",
  {
${body(zh)}
  },
  {
${body(en)}
  },
);
`;
  writeFileSync(file, out);
  writeFileSync(dictFile, dict);
  return { file, moved, texts: keys.size };
}

for (const file of process.argv.slice(2)) {
  const result = move(file);
  console.log(result.skipped ? `${result.file}: skipped (${result.skipped})` : `${result.file}: ${result.moved} calls, ${result.texts} texts`);
}
