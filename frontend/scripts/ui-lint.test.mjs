import { describe, expect, it } from "vitest";
import { countViolations } from "./ui-lint.mjs";

describe("ui-lint", () => {
  it("finds each rule", () => {
    const code = `<button onClick={x}>a</button><input value="" /><p className="text-[11px]" style={{ color: "#1f2937" }} />; if (window.confirm("x")) {}`;
    expect(countViolations("pages/a.tsx", code)).toEqual({ "native-control": 2, "font-size": 1, "hex-color": 1, "window-confirm": 1 });
  });
  it("allows the shared components, tokens and useConfirm", () => {
    const code = `<Button /> <Input /> <p className="text-xs text-muted-foreground" />; const [confirm] = useConfirm(); await confirm("x"); // #fff in a comment`;
    expect(countViolations("pages/a.tsx", code)).toEqual({});
    expect(countViolations("components/ui/button.tsx", "<button />")).toEqual({});
  });
});
