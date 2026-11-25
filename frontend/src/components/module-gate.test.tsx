import { afterEach, describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";

// Opening an optional module's address directly: the page while it is on, a
// bilingual notice while it is off, with the switch only for administrators.
const fill = (text: string, values?: Record<string, string | number>) => text.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key] ?? ""));
const pages: Record<string, { zh: object; en: object }> = {};
const read = (tree: object, path: string[]) => path.reduce<unknown>((node, part) => (node as Record<string, unknown> | undefined)?.[part], tree);
vi.mock("@/i18n", () => ({
  definePageMessages: (page: string, zh: object, en: object) => { pages[page] = { zh, en }; },
  useI18n: () => ({
    // The real page dictionary in one language at a time.
    t: (key: string, values?: Record<string, string | number>) => {
      const [page, ...path] = key.split(".");
      const text = pages[page] && read(pages[page][language], path);
      if (typeof text !== "string") throw new Error("missing text " + key);
      return fill(text, values);
    },
  }),
}));
let language: "zh" | "en" = "zh";
let role = "admin";
vi.mock("@/hooks/use-v8-query", () => ({ useV8Query: () => ({ data: { user: { role } } }) }));
vi.mock("@/api/v8", () => ({ v8Api: { call: async () => ({}), getCurrentSession: async () => ({}) } }));

const { ModuleGate } = await import("./module-gate");
const { DEFAULT_MODULES, resetPanelModulesForTests } = await import("@/lib/panel-modules");

function render(ready: boolean, on: boolean) {
  resetPanelModulesForTests({ modules: { ...DEFAULT_MODULES, vmlab: on }, ready });
  return renderToStaticMarkup(<ModuleGate module="vmlab" onNavigate={() => {}}><p>VM page</p></ModuleGate>);
}

// The notice is its own chunk: the first render starts loading it and shows
// the loading state; once it has arrived the gate shows it straight away.
expect(render(true, false)).not.toContain("module-off-notice");
await import("./module-off-notice");
await new Promise((resolve) => setTimeout(resolve, 0));

afterEach(() => {
  role = "admin";
  language = "zh";
  resetPanelModulesForTests();
});

describe("ModuleGate", () => {
  it("shows the page while the module is on", () => {
    const html = render(true, true);
    expect(html).toContain("VM page");
    expect(html).not.toContain("module-off-notice");
  });

  it("waits for the server before saying the module is off", () => {
    const html = render(false, false);
    expect(html).not.toContain("VM page");
    expect(html).not.toContain("module-off-notice");
  });

  it("tells an administrator the module is off and offers to turn it on", () => {
    const html = render(true, false);
    expect(html).not.toContain("VM page");
    expect(html).toContain("module-off-notice");
    expect(html).toContain("「虚拟机实验室」模块已关闭");
    expect(html).toContain("打开此模块");
    expect(html).toContain("前往模块设置");
    language = "en";
    const english = render(true, false);
    expect(english).toContain("The VM lab module is turned off");
    expect(english).toContain("Turn on this module");
    expect(english).toContain("Open module settings");
  });

  it("tells anyone else to ask an administrator, without the switch", () => {
    role = "user";
    const html = render(true, false);
    expect(html).toContain("module-off-notice");
    expect(html).toContain("请管理员");
    expect(html).not.toContain("打开此模块");
    expect(html).not.toContain("前往模块设置");
    language = "en";
    const english = render(true, false);
    expect(english).toContain("Ask an administrator");
    expect(english).not.toContain("Turn on this module");
  });
});
