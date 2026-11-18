import { describe, expect, it } from "vitest";
import { problemText } from "@/pages/audit-keep";

const t = (key: string, values?: Record<string, string | number>) => `${key}${values ? JSON.stringify(values) : ""}`;

describe("problemText", () => {
  it("names the host of a broken host chain", () => {
    expect(problemText(t, "host_chain:host-1", (id) => (id === "host-1" ? "web" : id))).toBe('auditKeep.problem_host_chain{"host":"web"}');
  });
  it("keeps the destination of a failing export", () => {
    expect(problemText(t, "export:syslog", (id) => id)).toBe('auditKeep.problem_export{"name":"syslog"}');
  });
  it("words the fixed problems and passes unknown ones through", () => {
    expect(problemText(t, "retention", (id) => id)).toBe("auditKeep.problem_retention");
    expect(problemText(t, "seal_offsite", (id) => id)).toBe("auditKeep.problem_seal_offsite");
    expect(problemText(t, "something_new", (id) => id)).toBe("something_new");
  });
});
