import { describe, expect, it } from "vitest";
import { routeFromPath } from "@/app/routes";
import { accountStatus, backupStatus, channelStatus, hostStatus, httpsStatus } from "./setup-wizard";
import type { AccountProfile } from "@/api/account";
import type { Channel, PanelBackupState, PanelHTTPS } from "./system-settings";
import type { Protection } from "./backup-protection";

const tx = (_zh: string, en: string, values?: Record<string, string | number>) =>
  en.replace(/\{(\w+)\}/g, (match, key: string) => String(values?.[key] ?? match));

const profile = (patch: Partial<AccountProfile>): AccountProfile => ({ id: "u1", username: "admin", role: "admin", displayName: "", email: "", mfaEnabled: true, mustChangePassword: false, mfaSetupRequired: false, ...patch });

const https = (patch: Partial<PanelHTTPS["settings"]>, selfSigned = true): PanelHTTPS => ({
  url: "https://203.0.113.10:8443", port: 8443, secure: true, needsPinning: selfSigned, plainAgents: 0, agents: {},
  certificate: { source: "installation", subject: "203.0.113.10", names: ["203.0.113.10"], notAfter: "2029-01-01T00:00:00Z", fingerprint: "6C:F2:35:E3:F7:C3", selfSigned },
  settings: { redirectBrowsers: true, blockAgentHttp: false, ...patch },
});

const channel = (patch: Partial<Channel>): Channel => ({ id: "c1", type: "dingtalk", name: "ops", enabled: true, events: [], ...patch });

const backup = (patch: Partial<PanelBackupState>): PanelBackupState => ({ scheduled: true, pending: false, bundles: [], last: { ok: true, time: "2026-11-12T03:00:00Z", reason: "daily", file: "a.tar", message: "" }, ...patch });

const panelPolicy = (enabled: boolean): Protection => ({ policyId: "p1", name: "panel", source: { kind: "panel" }, schedule: "daily", enabled, intervalSeconds: 86400, state: "ok", ageSeconds: 0, lastFailed: false });

describe("first-run wizard steps", () => {
  it("lives under the settings", () => {
    expect(routeFromPath("/setup")).toBe("settings");
  });

  it("asks for a new password, then two-factor sign-in", () => {
    expect(accountStatus(tx, { value: { profile: profile({ mustChangePassword: true }) } })).toMatchObject({ done: false, summary: expect.stringContaining("initial password") });
    expect(accountStatus(tx, { value: { profile: profile({ mfaEnabled: false }) } })).toMatchObject({ done: false, summary: expect.stringContaining("Two-factor") });
    expect(accountStatus(tx, { value: { profile: profile({}) } }).done).toBe(true);
  });

  it("names a status it could not read instead of guessing", () => {
    for (const status of [accountStatus(tx, { error: "network down" }), httpsStatus(tx, { error: "network down" }, true), hostStatus(tx, { error: "network down" }), channelStatus(tx, { error: "network down" }), backupStatus(tx, { error: "network down" }, { value: [] })]) {
      expect(status).toMatchObject({ done: false, summary: expect.stringContaining("network down") });
    }
  });

  it("sends a plain-HTTP visitor to the HTTPS address and wants the redirect on", () => {
    expect(httpsStatus(tx, { value: https({}) }, false)).toMatchObject({ done: false, summary: expect.stringContaining("https://203.0.113.10:8443") });
    expect(httpsStatus(tx, { value: https({ redirectBrowsers: false }) }, true)).toMatchObject({ done: false, summary: expect.stringContaining("redirect") });
    expect(httpsStatus(tx, { value: https({}) }, true)).toMatchObject({ done: true, summary: expect.stringContaining("6C:F2:35:E3") });
    expect(httpsStatus(tx, { value: https({}, false) }, true)).toMatchObject({ done: true, summary: expect.stringContaining("trusted") });
  });

  it("counts a host only once one is online", () => {
    expect(hostStatus(tx, { value: [] })).toMatchObject({ done: false, summary: expect.stringContaining("No hosts") });
    expect(hostStatus(tx, { value: [{ status: "offline" }, { status: "pending" }] })).toMatchObject({ done: false, summary: expect.stringContaining("none online") });
    expect(hostStatus(tx, { value: [{ status: "online" }, { status: "offline" }] })).toMatchObject({ done: true, summary: "2 host(s) connected, 1 online." });
  });

  it("only counts a channel whose test message arrived, and says why one failed", () => {
    expect(channelStatus(tx, { value: [] })).toMatchObject({ done: false, summary: expect.stringContaining("No channel") });
    expect(channelStatus(tx, { value: [channel({})] })).toMatchObject({ done: false, summary: expect.stringContaining("no test was sent") });
    expect(channelStatus(tx, { value: [channel({ lastStatus: "failed", lastError: "HTTP 403 from the robot" })] })).toMatchObject({ done: false, summary: expect.stringContaining("HTTP 403 from the robot") });
    expect(channelStatus(tx, { value: [channel({ lastStatus: "success", enabled: false })] }).done).toBe(false);
    expect(channelStatus(tx, { value: [channel({ lastStatus: "failed" }), channel({ id: "c2", lastStatus: "success" })] }).done).toBe(true);
  });

  it("wants daily local backups that work and an off-site copy", () => {
    expect(backupStatus(tx, { value: backup({ scheduled: false }) }, { value: [] })).toMatchObject({ done: false, summary: expect.stringContaining("not installed") });
    expect(backupStatus(tx, { value: backup({ last: { ok: false, time: "", reason: "daily", file: "", message: "disk full" } }) }, { value: [panelPolicy(true)] })).toMatchObject({ done: false, summary: expect.stringContaining("disk full") });
    expect(backupStatus(tx, { value: backup({}) }, { value: [] })).toMatchObject({ done: false, summary: expect.stringContaining("off-site") });
    expect(backupStatus(tx, { value: backup({}) }, { value: [panelPolicy(false)] }).done).toBe(false);
    expect(backupStatus(tx, { value: backup({}) }, { value: [panelPolicy(true)] }).done).toBe(true);
    expect(backupStatus(tx, { value: backup({ last: undefined }) }, { value: [panelPolicy(true)] })).toMatchObject({ done: true, summary: expect.stringContaining("tonight") });
  });
});
