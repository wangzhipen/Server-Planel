import { describe, expect, it } from "vitest";
import { editorTarget, insertableCode, registerEditorTarget } from "./ide-target";

describe("editor target", () => {
  it("keeps the newest editor and forgets it when it leaves", () => {
    const first = { id: "a", label: "a.ts", insert: () => true };
    const second = { id: "b", label: "b.ts", insert: () => true };
    const dropFirst = registerEditorTarget(first);
    const dropSecond = registerEditorTarget(second);
    expect(editorTarget()?.id).toBe("b");
    dropFirst();
    expect(editorTarget()?.id).toBe("b");
    dropSecond();
    expect(editorTarget()).toBeNull();
  });
  it("drops the code block's last newline only", () => {
    expect(insertableCode("a\nb\n")).toBe("a\nb");
    expect(insertableCode("a\n\n")).toBe("a\n");
  });
});
