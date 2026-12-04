import { describe, expect, it } from "vitest";
import { authorizeCommand, isEmergencySsh, isLocalShell, localShellName, parseEmergencyHosts } from "./local-shell";

describe("terminals on this computer", () => {
  it("counts emergency SSH tabs as this computer's, not the panel's", () => {
    expect(isLocalShell("local:cmd")).toBe(true);
    expect(isLocalShell("ssh:0123456789abcdef")).toBe(true);
    expect(isEmergencySsh("ssh:0123456789abcdef")).toBe(true);
    expect(isEmergencySsh("local:cmd")).toBe(false);
    expect(isLocalShell("host-1")).toBe(false);
    expect(localShellName("ssh:0123456789abcdef")).toBe("SSH 01234567");
  });
  it("reads the client's list and leaves out anything malformed", () => {
    expect(parseEmergencyHosts({ entries: [{ id: "a", name: "web", address: "10.0.0.1", port: 22, user: "root", publicKey: "ssh-ed25519 AAA" }, { id: 3 }, null] }).map((host) => host.id)).toEqual(["a"]);
    expect(parseEmergencyHosts(null)).toEqual([]);
  });
  it("puts the public key on the host without letting a quote break out", () => {
    expect(authorizeCommand("ssh-ed25519 AAAA x'; rm -rf /")).toContain("echo 'ssh-ed25519 AAAA x; rm -rf /' >> ~/.ssh/authorized_keys");
  });
});
