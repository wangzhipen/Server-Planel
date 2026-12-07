import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";

// Renders each host-key state with the real dictionary.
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
vi.mock("@/api/v8", () => ({ v8Api: { call: async () => ({}) } }));
vi.mock("@/components/ui/toast", () => ({ useToast: () => ({ toast: () => {} }) }));
vi.mock("@/lib/formatters", () => ({ formatTimestamp: (value: string) => value }));

const presented = { keyType: "ssh-ed25519", fingerprint: "SHA256:presentedKeyFingerprint" };
const trusted = { keyType: "ssh-ed25519", fingerprint: "SHA256:trustedKeyFingerprint", trustedBy: "admin", trustedAt: "2026-11-24T08:00:00Z" };
const base = { hostId: "h1", address: "203.0.113.7", port: 22 };
const noop = () => {};

describe("SSH host key", () => {
  it("renders every state", async () => {
    const { SSHHostKeyView, SSHHostKeyButton, isHostKeyError } = await import("./ssh-host-key");
    expect(renderToStaticMarkup(<SSHHostKeyButton hostId="h1" isAdmin />)).toContain("SSH host key");

    const unknown = renderToStaticMarkup(<SSHHostKeyView state={{ ...base, status: "unknown", presented, trusted: null }} isAdmin checked={false} onChecked={noop} />);
    expect(unknown).toContain("not trusted yet");
    expect(unknown).toContain("SHA256:presentedKeyFingerprint");
    expect(unknown).toContain("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub");
    expect(unknown).toContain("fingerprint matches");
    expect(unknown).toContain("No key is trusted yet");
    expect(unknown).toContain("203.0.113.7:22");

    const changed = renderToStaticMarkup(<SSHHostKeyView state={{ ...base, status: "changed", presented, trusted }} isAdmin checked onChecked={noop} />);
    expect(changed).toContain("Host key changed");
    expect(changed).toContain('role="alert"');
    expect(changed).toContain("SHA256:trustedKeyFingerprint");
    expect(changed).toContain("Confirmed by admin");

    const ok = renderToStaticMarkup(<SSHHostKeyView state={{ ...base, status: "trusted", source: "panel", presented: trusted, trusted }} isAdmin checked={false} onChecked={noop} />);
    expect(ok).toContain("connections work");
    expect(ok).not.toContain("ssh-keygen");

    expect(renderToStaticMarkup(<SSHHostKeyView state={{ ...base, status: "trusted", source: "config", presented, trusted: null }} isAdmin checked={false} onChecked={noop} />)).toContain("known_hosts");
    expect(renderToStaticMarkup(<SSHHostKeyView state={{ ...base, status: "unreachable", trusted: null }} isAdmin checked={false} onChecked={noop} />)).toContain("did not answer");

    // A member sees the key but cannot trust it.
    const member = renderToStaticMarkup(<SSHHostKeyView state={{ ...base, status: "unknown", presented, trusted: null }} isAdmin={false} checked={false} onChecked={noop} />);
    expect(member).toContain("Only admins");
    expect(member).not.toContain("ssh-keygen");

    const rsa = renderToStaticMarkup(<SSHHostKeyView state={{ ...base, status: "unknown", presented: { keyType: "ssh-rsa", fingerprint: "SHA256:x" }, trusted: null }} isAdmin checked={false} onChecked={noop} />);
    expect(rsa).toContain("ssh_host_rsa_key.pub");

    const refused = Object.assign(new Error("SSH host key is not trusted yet; an admin can check its fingerprint and trust it"), { status: 412 });
    expect(isHostKeyError(refused)).toBe(true);
    expect(isHostKeyError(Object.assign(new Error("SSH authentication failed"), { status: 502 }))).toBe(false);

    expect(Object.keys(pages.sshHostKey.zh).sort()).toEqual(Object.keys(pages.sshHostKey.en).sort());
  });
});
