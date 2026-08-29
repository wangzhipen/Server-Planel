import { describe, expect, it } from "vitest";
import {
  cronExpressionValid,
  operationResponseSucceeded,
  parseProcesses,
  parseWebsiteSslStatus,
} from "@/pages/operations-pages";

describe("React core operation adapters", () => {
  it("parses the fixed Linux process output without trusting arbitrary command data", () => {
    const rows = parseProcesses(
      "  PID USER COMMAND %CPU %MEM\n  42 root nginx 1.2 0.4\ninvalid",
    );
    expect(rows).toEqual([
      {
        pid: 42,
        user: "root",
        command: "nginx",
        cpu: "1.2",
        memory: "0.4",
        startTime: "-",
        elapsedSeconds: 0,
        raw: "  42 root nginx 1.2 0.4",
      },
    ]);
  });

  it("ignores malformed process rows", () => {
    expect(
      parseProcesses("PID USER COMMAND\nsecret not a process row"),
    ).toEqual([]);
  });

  it("only reports process termination success for successful task states", () => {
    expect(
      operationResponseSucceeded(
        { success: true, result: { status: "failed" } },
        "processes",
        "terminate",
      ),
    ).toBe(false);
    expect(
      operationResponseSucceeded(
        { success: true, result: { status: "already-exited" } },
        "processes",
        "terminate",
      ),
    ).toBe(true);
    expect(
      operationResponseSucceeded(
        { success: true, result: {} },
        "processes",
        "terminate",
      ),
    ).toBe(false);
  });

  it("validates standard cron fields before allowing a write", () => {
    expect(cronExpressionValid("0 2 * * *")).toBe(true);
    expect(cronExpressionValid("0 2 * * *; touch /tmp/x")).toBe(false);
    expect(cronExpressionValid("0 2 * *")).toBe(false);
  });

  it("classifies certificate expiry from real openssl output", () => {
    const now = new Date("2026-08-29T00:00:00Z");
    expect(
      parseWebsiteSslStatus(
        "subject=CN = example.test\nissuer=Example CA\nnotBefore=Aug 1 00:00:00 2026 GMT\nnotAfter=Sep 10 00:00:00 2026 GMT",
        now,
      ),
    ).toMatchObject({ state: "expiring", issuer: "Example CA" });
    expect(parseWebsiteSslStatus("certificate is not configured", now)).toEqual(
      {
        state: "missing",
      },
    );
  });
});
