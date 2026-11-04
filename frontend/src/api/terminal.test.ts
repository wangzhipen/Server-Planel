import { describe, expect, it } from "vitest";
import {
  normalizeTerminalInput,
  terminalOutputFromFrame,
} from "@/api/terminal";
import { v8FileURL, v8TerminalURL } from "@/api/v8";

describe("WebShellInputOutputTest", () => {
  it.each(["1", "0", "123", "-12", "1.5", "1e3", "true", "false", "null", '"quoted"', '{"status":"ok"}', "[1,2]"])("preserves literal PTY output %s", (payload) => {
    expect(terminalOutputFromFrame({ type: "data", payload })).toBe(payload);
  });
  it("terminates a form command for the interactive PTY", () => {
    expect(normalizeTerminalInput("echo v86-terminal-ok")).toBe(
      "echo v86-terminal-ok\n",
    );
  });

  it("does not duplicate an existing line terminator", () => {
    expect(normalizeTerminalInput("pwd\n")).toBe("pwd\n");
    expect(normalizeTerminalInput("pwd\r")).toBe("pwd\r");
  });

  it("renders Agent TunnelFrame data payloads", () => {
    expect(
      terminalOutputFromFrame({
        type: "data",
        payload: "v86-terminal-ok\r\n",
      }),
    ).toBe("v86-terminal-ok\r\n");
    expect(
      terminalOutputFromFrame({ type: "data", payload: "v86-terminal-ok\r\n" }),
    ).toBe("v86-terminal-ok\r\n");
  });

  it("keeps the direct terminal output envelope compatible", () => {
    expect(
      terminalOutputFromFrame({ type: "output", data: "alternate-output" }),
    ).toBe("alternate-output");
  });

  it("ignores non-output frames", () => {
    expect(terminalOutputFromFrame({ type: "opened" })).toBeUndefined();
    expect(
      terminalOutputFromFrame({
        type: "data",
        payload: { status: "ok" },
      }),
    ).toBeUndefined();
  });
});

describe("unified host socket URLs", () => {
  it("does not let the page select direct versus Agent transport", () => {
    expect(v8TerminalURL("host/a", "direct")).toBe("/ws/v8/terminal?hostId=host%2Fa");
    expect(v8TerminalURL("host/a", "agent")).toBe("/ws/v8/terminal?hostId=host%2Fa");
    expect(v8FileURL("host/a", "direct")).toBe("/ws/v8/files?hostId=host%2Fa");
    expect(v8FileURL("host/a", "agent")).toBe("/ws/v8/files?hostId=host%2Fa");
  });
});
