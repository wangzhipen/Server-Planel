import { describe, expect, it } from "vitest";
import { parseProcesses } from "@/pages/operations-pages";

describe("React core operation adapters", () => {
  it("parses the fixed Linux process output without trusting arbitrary command data", () => {
    const rows = parseProcesses("  PID USER COMMAND %CPU %MEM\n  42 root nginx 1.2 0.4\ninvalid");
    expect(rows).toEqual([{ pid: 42, user: "root", command: "nginx", cpu: "1.2", memory: "0.4", startTime: "-", elapsedSeconds: 0, raw: "  42 root nginx 1.2 0.4" }]);
  });

  it("ignores malformed process rows", () => {
    expect(parseProcesses("PID USER COMMAND\nsecret not a process row")).toEqual([]);
  });
});
