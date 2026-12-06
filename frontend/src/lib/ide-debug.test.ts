import { describe, expect, it } from "vitest";
import { appendOutput, breakpointCount, cleanLines, debugLanguageOf, defaultProgram, movedBreakpoints, parseScopes, parseSnapshot, splitArgs, toggleLine, withLines } from "@/lib/ide-debug";

describe("ide debug", () => {
  it("reads the debugger's answers", () => {
    const snap = parseSnapshot({ state: "stopped", language: "go", output: "hi\n", stopped: { reason: "breakpoint", threadId: 3, frames: [{ id: 1000, name: "main.half", path: "cmd/main.go", line: 7 }, { id: 1001, name: "runtime.main", path: "/usr/lib/go/src/runtime/proc.go", line: 283, external: true }] }, breakpoints: { "cmd/main.go": [7, 7, -1] } });
    expect(snap.state).toBe("stopped");
    expect(snap.stopped?.frames[0]).toEqual({ id: 1000, name: "main.half", path: "cmd/main.go", line: 7, column: 1, external: false });
    expect(snap.stopped?.frames[1].external).toBe(true);
    expect(snap.breakpoints).toEqual({ "cmd/main.go": [7] });
    expect(parseSnapshot({ state: "weird" }).state).toBe("none");
    expect(parseSnapshot({ state: "ended", exitCode: 0 }).exitCode).toBe(0);
    expect(parseScopes([{ name: "Locals", ref: 5, variables: [{ name: "total", value: "21", type: "int" }] }, { name: "Globals", ref: 6, expensive: true }])).toEqual([
      { name: "Locals", ref: 5, expensive: false, variables: [{ name: "total", value: "21", type: "int", ref: 0 }] },
      { name: "Globals", ref: 6, expensive: true, variables: null },
    ]);
  });

  it("picks what to debug for the open file", () => {
    expect(debugLanguageOf("cmd/server/main.go")).toBe("go");
    expect(debugLanguageOf("app.py")).toBe("python");
    expect(debugLanguageOf("index.ts")).toBeNull();
    expect(defaultProgram("cmd/server/main.go", "go")).toBe("cmd/server");
    expect(defaultProgram("main.go", "go")).toBe(".");
    expect(defaultProgram("tools/run.py", "python")).toBe("tools/run.py");
    expect(defaultProgram("README.md", "python")).toBe("");
  });

  it("splits arguments like a shell", () => {
    expect(splitArgs(`--port 8080 "hello world" 'a b' x\\ y ""`)).toEqual(["--port", "8080", "hello world", "a b", "x y", ""]);
    expect(splitArgs("   ")).toEqual([]);
  });

  it("keeps breakpoints per file", () => {
    expect(cleanLines([3, 1, 3, 0, 2.5, "x"])).toEqual([1, 3]);
    expect(toggleLine([1, 5], 5)).toEqual([1]);
    expect(toggleLine([5], 2)).toEqual([2, 5]);
    let points = withLines({}, "a.go", [4, 2]);
    points = withLines(points, "src/b.py", [1]);
    expect(breakpointCount(points)).toBe(3);
    expect(withLines(points, "a.go", [])).toEqual({ "src/b.py": [1] });
    expect(movedBreakpoints(points, "src", "lib")).toEqual({ "a.go": [2, 4], "lib/b.py": [1] });
    expect(movedBreakpoints(points, "a.go", null)).toEqual({ "src/b.py": [1] });
  });

  it("keeps the console's last lines", () => {
    expect(appendOutput("a\n", "b\n")).toBe("a\nb\n");
    expect(appendOutput("one\ntwo\n", "three\n", 10)).toBe("three\n");
  });
});
