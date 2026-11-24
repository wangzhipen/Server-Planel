import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";

// Renders the host comparison, the align plan and the group check with the
// real dictionary.
const pages: Record<string, { zh: Record<string, string>; en: Record<string, string> }> = {};
const fill = (text: string, values?: Record<string, string | number>) => text.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key] ?? ""));
vi.mock("@/i18n", () => ({
  localize: (_zh: string, en: string) => en,
  storedLanguage: () => "en-US",
  definePageMessages: (page: string, zh: Record<string, string>, en: Record<string, string>) => { pages[page] = { zh, en }; },
  useI18n: () => ({
    t: (key: string, values?: Record<string, string | number>) => {
      const [page, name] = key.split(".");
      const text = pages[page]?.en[name];
      if (text === undefined) throw new Error("missing text " + key);
      return fill(text, values);
    },
    tx: (_zh: string, en: string, values?: Record<string, string | number>) => fill(en, values),
  }),
}));
vi.mock("@/api/v8", () => ({ v8Api: { call: async () => ({}) } }));
vi.mock("@/components/ui/toast", () => ({ useToast: () => ({ toast: () => {} }) }));

describe("host compare", () => {
  it("renders the differences, the plan and the group check", async () => {
    const { HostDifferences, AlignPlanCard, stepText } = await import("./host-compare");
    const { GroupCheckView } = await import("@/components/group-consistency");
    const result = {
      withId: "h2", withName: "web02", alignable: 2, fingerprint: true, crossDistro: true,
      differences: [
        { category: "software", key: "redis", kind: "only_other" as const, other: "7.2", align: { tool: "software.install", arguments: { software: "redis" } } },
        { category: "listen", key: "tcp:0.0.0.0:8080", kind: "only_this" as const, this: "python3" },
        { category: "unit", key: "cron.service", kind: "different" as const, this: "disabled", other: "enabled running", align: { tool: "service.enable", arguments: { service: "cron" } } },
        { category: "config", key: "/etc/nginx/nginx.conf", kind: "different" as const, this: "aaa 10", other: "bbb 12" },
      ],
    };
    const chosen = new Set(["software\u0000redis"]);
    const html = renderToStaticMarkup(<HostDifferences result={result} categoryName={(c) => c} chosen={chosen} onChosen={() => {}} selectable />);
    expect(html).toContain("Only web02");
    expect(html).toContain("Only this host");
    expect(html).toContain("Different");
    expect(html).toContain("Install redis");
    expect(html).toContain("different distributions");
    expect(html.match(/type="checkbox"/g)?.length).toBe(2);
    expect(renderToStaticMarkup(<HostDifferences result={{ ...result, differences: [], crossDistro: false }} categoryName={(c) => c} chosen={new Set()} onChosen={() => {}} selectable={false} />)).toContain("do not differ");

    const t = (key: string, values?: Record<string, string | number>) => fill(pages[key.split(".")[0]].en[key.split(".")[1]], values);
    expect(stepText({ tool: "service.start", arguments: { service: "nginx" } }, t)).toBe("Start nginx");
    const waiting = renderToStaticMarkup(<AlignPlanCard plan={{ planId: "p1", state: "WAITING_CONFIRMATION", steps: [{ stepId: "s1", tool: "software.install", arguments: { software: "redis" }, status: "PENDING" }] }} onPlan={() => {}} onFinished={() => {}} />);
    expect(waiting).toContain("Waiting for you");
    expect(waiting).toContain("Confirm and run");
    const failed = renderToStaticMarkup(<AlignPlanCard plan={{ planId: "p1", state: "PARTIAL_SUCCESS", steps: [{ stepId: "s1", tool: "software.install", arguments: { software: "redis" }, status: "SUCCESS" }, { stepId: "s2", tool: "service.enable", arguments: { service: "cron" }, status: "FAILED", errorMessage: "unit not found" }] }} onPlan={() => {}} onFinished={() => {}} />);
    expect(failed).toContain("Partly done");
    expect(failed).toContain("unit not found");
    expect(failed).not.toContain("Confirm and run");

    const check = { groupId: "g1", enabled: true, checkedAt: "2026-11-24T08:00:00Z", hosts: 3, outliers: [{ hostId: "h3", name: "web03", count: 2, entries: [{ category: "software", key: "redis", value: "7.2", usualMissing: true }, { category: "unit", key: "nginx.service", value: "disabled", usual: "enabled running" }] }] };
    const view = renderToStaticMarkup(<GroupCheckView check={check} busy={false} onToggle={() => {}} onRun={() => {}} />);
    expect(view).toContain("web03: 2 entries differ");
    expect(view).toContain("most have none");
    expect(view).toContain("most have enabled running");
    expect(view).toContain("Checked 3 hosts");
    expect(renderToStaticMarkup(<GroupCheckView check={{ ...check, outliers: [] }} busy={false} onToggle={() => {}} onRun={() => {}} />)).toContain("No host differs");
    expect(renderToStaticMarkup(<GroupCheckView check={{ ...check, hosts: 1, outliers: [] }} busy={false} onToggle={() => {}} onRun={() => {}} />)).toContain("Fewer than two hosts");
    expect(renderToStaticMarkup(<GroupCheckView check={{ groupId: "g1", enabled: false, hosts: 0, outliers: [] }} busy={false} onToggle={() => {}} onRun={() => {}} />)).toContain("Not checked yet");
    expect(Object.keys(pages.changes.zh).sort()).toEqual(Object.keys(pages.changes.en).sort());
  });
});
