import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const frontend = path.join(root, "frontend");
const require = createRequire(import.meta.url);
const ts = require(path.join(frontend, "node_modules", "typescript", "lib", "typescript.js"));

const blocker = /\b(agent(?:\s+tunnel)?|ssh direct|direct ssh|relay|v8 runtime|runtime|provider(?: registry)?|generated client|contract hash|frontend hash|rfb|websocket|generation|lease|fallback|broker|tool engine|mcp runtime)\b|前端接口客户端/i;
const technicalWhitelist = [
  /^settings(?:\.|$)/,
  /^settings\.(runtime|agent|about)(?:\.|$)/,
  /^settings\.aboutTechnicalHint$/,
  /^runtime(?:\.|$)/,
  /^plugins\.backendRuntime$/,
  /^mcp(?:\.|$)/,
  /^extensions(?:\.|$)/,
  /^common\.(runtime|v8Api)$/,
];

const exceptions=JSON.parse(readFileSync(path.join(root,"scripts","v8-product-copy-exceptions.json"),"utf8"));

const dictionaries = [
  ["zh-CN", path.join(frontend, "src", "i18n", "zh-CN.ts"), "zhCN"],
  ["en-US", path.join(frontend, "src", "i18n", "en-US.ts"), "enUS"],
];

function loadDictionary(file, exportName) {
  const source = readFileSync(file, "utf8");
  const output = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
    fileName: file,
  }).outputText;
  return import(`data:text/javascript;charset=utf-8,${encodeURIComponent(output)}`).then((module) => module[exportName]);
}

function walk(value, prefix, result, language) {
  if (typeof value === "string") {
    const exception=exceptions[prefix];
    if(exception?.values?.[language]!==undefined){
      if(!exception.reason || exception.values[language]!==value)result.push({key:prefix,value:"Exception changed; review its exact text and reason"});
      return;
    }
    if (!technicalWhitelist.some((pattern) => pattern.test(prefix)) && blocker.test(value)) {
      result.push({ key: prefix, value });
    }
    return;
  }
  if (!value || typeof value !== "object") return;
  for (const [key, child] of Object.entries(value)) walk(child, prefix ? `${prefix}.${key}` : key, result, language);
}

const violations = [];
for (const [language, file, exportName] of dictionaries) {
  const dictionary = await loadDictionary(file, exportName);
  const values = [];
  walk(dictionary, "", values, language);
  for (const item of values) violations.push({ language, ...item });
}

if (violations.length) {
  console.error("V8 product copy gate: FAIL");
  for (const item of violations) console.error(`${item.language} ${item.key}: ${item.value}`);
  process.exitCode = 1;
} else {
  console.log("V8 product copy gate: PASS (ordinary translation values contain no engineering blockers)");
}
