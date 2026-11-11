import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { Input } from "./input";
import { Select } from "./select";

describe("Input and Select", () => {
  it("render native controls with the shared look and pass props through", () => {
    const input = renderToStaticMarkup(<Input placeholder="panel.example.com" disabled className="font-mono" />);
    expect(input).toContain('type="text"');
    expect(input).toContain("disabled");
    expect(input).toContain("font-mono");
    expect(input).toContain("rounded-md");
    const select = renderToStaticMarkup(<Select value="b" onChange={() => {}}><option value="a">A</option><option value="b">B</option></Select>);
    expect(select).toContain("<select");
    expect(select).toContain('value="b" selected');
  });
});
