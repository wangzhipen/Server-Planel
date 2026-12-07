import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";

// Renders each state of the SSH → Agent dialog with the real dictionary.
const pages: Record<string, { zh: Record<string, string>; en: Record<string, string> }> = {};
const fill = (text: string, values?: Record<string, string | number>) => text.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key] ?? ""));
const english = (key: string, values?: Record<string, string | number>) => {
  const [page, name] = key.split(".");
  const text = pages[page]?.en[name];
  if (text === undefined) throw new Error("missing text " + key);
  return fill(text, values);
};
vi.mock("@/i18n", () => ({
  localize: (_zh: string, en: string) => en,
  definePageMessages: (page: string, zh: Record<string, string>, en: Record<string, string>) => { pages[page] = { zh, en }; },
  translate: (key: string, values?: Record<string, string | number>) => english(key, values),
  useI18n: () => ({ t: english }),
}));
vi.mock("@/api/v8", () => ({ v8Api: { call: async () => ({ state: "running" }) } }));
vi.mock("@/components/ui/toast", () => ({ useToast: () => ({ toast: () => {} }) }));

describe("SSH to Agent", () => {
  it("renders every state", async () => {
    const { SSHInstallState, SSHToAgentButton } = await import("./ssh-to-agent");
    expect(renderToStaticMarkup(<SSHToAgentButton hostId="h1" onDone={() => {}} />)).toContain("Switch to Agent");
    expect(renderToStaticMarkup(<SSHInstallState job={null} />)).toContain("sudo without a password");
    expect(renderToStaticMarkup(<SSHInstallState job={{ state: "running" }} />)).toContain("Installing");
    expect(renderToStaticMarkup(<SSHInstallState job={{ state: "done" }} />)).toContain("now connects through it");
    const failed = renderToStaticMarkup(<SSHInstallState job={{ state: "failed", reason: "exit", detail: "1", output: "systemd is required" }} />);
    expect(failed).toContain("exit code 1");
    expect(failed).toContain("systemd is required");
    expect(failed).toContain("still uses Direct SSH");
    expect(renderToStaticMarkup(<SSHInstallState job={{ state: "failed", reason: "connect", detail: "dial tcp: timeout", restoreFailed: true }} />)).toContain("set the connection back to SSH");
    expect(Object.keys(pages.sshToAgent.zh).sort()).toEqual(Object.keys(pages.sshToAgent.en).sort());
  });
});
