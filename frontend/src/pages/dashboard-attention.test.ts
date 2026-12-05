import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import "@/i18n/pages/duty";
import { dutyTitle, type DutyItem } from "@/pages/dashboard-attention";
import { dutyTray } from "@/desktop/shell/tray-waiting";

const item = (kind: string, params: Record<string, string> = {}): DutyItem => ({ key: kind, group: "decide", kind, title: "server fallback", params, ref: { type: "x" }, actor: "system", at: "2026-11-16T10:00:00Z", actions: [] });

describe("duty card (design D)", () => {
  it("words every kind the server sends, in both languages", () => {
    const source = readFileSync(resolve(__dirname, "../../../internal/duty/kinds.go"), "utf8");
    const kinds = [...source.matchAll(/^\tKind\w+\s*=\s*"(\w+)"/gm)].map((match) => match[1]);
    expect(kinds.length).toBeGreaterThan(30);
    for (const language of ["zh-CN", "en-US"] as const) {
      const t = createTranslator(language);
      for (const kind of kinds) expect(t(`duty.k_${kind}`), `${language} ${kind}`).not.toBe(`duty.k_${kind}`);
    }
  });

  it("fills the facts and words the outcome", () => {
    const en = createTranslator("en-US");
    expect(dutyTitle(item("host_expiring", { name: "web-01", days: "3" }), en)).toBe("Server expires in 3 days: web-01");
    expect(dutyTitle(item("auto_fix_problem", { outcome: "unresolved", runbook: "Restart service" }), en)).toBe("Automatic fix did not clear the alert: Restart service");
    expect(dutyTitle(item("change_sensitive", { what: "account key:root:SHA256:x", category: "account", key: "key:root:SHA256:abc", count: "2", host: "web-01" }), en)).toBe("Change made outside the panel to confirm: Accounts SSH key of root SHA256:abc +1 (web-01)");
    const zh = createTranslator("zh-CN");
    expect(dutyTitle(item("auto_fix_problem", { outcome: "failed", runbook: "重启服务" }), zh)).toBe("自动处置失败：重启服务");
    // Panel alerts carry both languages in one title; the reader gets theirs.
    expect(dutyTitle(item("alert_critical", { title: "审计日志完整性校验失败 / Audit log integrity check failed" }), zh)).toBe("严重告警未确认：审计日志完整性校验失败");
  });

  it("falls back to the server's title for a kind it does not know", () => {
    expect(dutyTitle(item("something_new"), createTranslator("en-US"))).toBe("server fallback");
  });

  it("gives the tray the decide count and the streak only", () => {
    expect(dutyTray({ groups: [{ group: "decide", total: 4 }, { group: "handled", total: 9 }], streak: 0 })).toEqual({ t: "trayDuty", count: 4, streak: 0 });
    expect(dutyTray({ groups: [{ group: "decide", total: 0 }], streak: 6 })).toEqual({ t: "trayDuty", count: 0, streak: 6 });
    expect(dutyTray(undefined)).toEqual({ t: "trayDuty", count: 0, streak: 0 });
  });
});
