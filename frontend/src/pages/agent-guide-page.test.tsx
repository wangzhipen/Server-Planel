import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";

// Renders the guide for an HTTPS panel with the real dictionary text, so a
// missing key or a command out of step with the generator shows up here.
const pages: Record<string, { zh: Record<string, string>; en: Record<string, string> }> = {};
const fill = (text: string, values?: Record<string, string | number>) => text.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key] ?? ""));
const lookup = (key: string, values?: Record<string, string | number>) => {
  const [page, name] = key.split(".");
  const text = pages[page]?.en[name];
  if (text === undefined) throw new Error("missing text " + key);
  return fill(text, values);
};
vi.mock("@/i18n", () => ({
  definePageMessages: (page: string, zh: Record<string, string>, en: Record<string, string>) => { pages[page] = { zh, en }; },
  useI18n: () => ({ t: lookup, tx: (_zh: string, en: string, values?: Record<string, string | number>) => fill(en, values) }),
}));
vi.mock("@/components/ui/toast", () => ({ useToast: () => ({ toast: () => {} }) }));
vi.mock("@/lib/desktop", () => ({ panelOrigin: () => "https://113.44.208.126:8443" }));

describe("Agent guide", () => {
  it("shows the commands the panel generates for an HTTPS panel", async () => {
    (globalThis as { window?: unknown }).window ??= { addEventListener: () => {}, removeEventListener: () => {} };
    const { AgentGuidePage } = await import("./agent-guide-page");
    const html = renderToStaticMarkup(<AgentGuidePage onNavigate={() => {}} />);
    for (const part of ["$(command -v sudo) env INSTALL_SCRIPT=", "PANEL_CA_SHA256=", "|| wget -qO", "sha256sum -c", "curl -sk -o /dev/null", "-PanelCaThumbprint", "arm64", "Switch to Agent", "/agent/windows/bootstrap.ps1", "Windows servers", "Get-Service ServerPanelAgent", "sudo: command not found", "underlying connection was closed"]) {
      expect(html).toContain(part.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/'/g, "&#x27;").replace(/</g, "&lt;").replace(/>/g, "&gt;"));
    }
    expect(html).not.toContain("| sudo TOKEN");
    expect(Object.keys(pages.agentGuide.zh).sort()).toEqual(Object.keys(pages.agentGuide.en).sort());
  });
});
