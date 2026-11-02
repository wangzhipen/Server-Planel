import { describe, expect, it } from "vitest";
import { buildPreview, previewEntry, resolvePath } from "./project-preview";

describe("project preview", () => {
  it("finds the page to open", () => {
    expect(previewEntry([{ path: "server.js" }, { path: "public/index.html" }])).toBe("public/index.html");
    expect(previewEntry([{ path: "about.html" }, { path: "index.html" }])).toBe("index.html");
    expect(previewEntry([{ path: "docs/a.htm" }])).toBe("docs/a.htm");
    expect(previewEntry([{ path: "main.py" }])).toBe("");
  });

  it("reads references against the page's folder", () => {
    expect(resolvePath("index.html", "css/a.css")).toBe("css/a.css");
    expect(resolvePath("public/index.html", "./app.js?v=1")).toBe("public/app.js");
    expect(resolvePath("public/pages/a.html", "../b.html#x")).toBe("public/b.html");
    expect(resolvePath("public/index.html", "/root.css")).toBe("root.css");
    expect(resolvePath("index.html", "https://cdn.example/a.js")).toBe("");
    expect(resolvePath("index.html", "//cdn.example/a.js")).toBe("");
    expect(resolvePath("index.html", "../../etc/passwd")).toBe("");
  });

  it("puts local files into the page and leaves the rest", () => {
    const files = [
      { path: "index.html", content: `<html><head><link rel="stylesheet" href="a.css"><link rel="stylesheet" href="https://cdn.example/x.css"><link rel="icon" href="a.css"></head><body><img src="l.svg"><img src="p.png"><script src="a.js"></script><script src="https://cdn.example/y.js"></script><script type="module" src="m.js"></script></body></html>` },
      { path: "a.css", content: "body{color:red}" },
      { path: "a.js", content: `const a="$&$1</script>";` },
      { path: "m.js", content: "export {}" },
      { path: "l.svg", content: "<svg/>" },
    ];
    const html = buildPreview(files, "index.html");
    expect(html).toContain("<style>body{color:red}</style>");
    expect(html).toContain(`href="https://cdn.example/x.css"`);
    expect(html).toContain(`rel="icon"`);
    expect(html).toContain(`<script>const a="$&$1<\\/script>";</script>`);
    expect(html).toContain(`src="https://cdn.example/y.js"`);
    expect(html).toContain(`<script type="module">export {}</script>`);
    expect(html).toContain("data:image/svg+xml");
    expect(html).toContain(`src="p.png"`);
    expect(html.indexOf("spPreview")).toBeLessThan(html.indexOf("<style>"));
  });

  it("handles a fragment with no head", () => {
    expect(buildPreview([{ path: "a.html", content: "<h1>x</h1>" }], "a.html")).toContain("<h1>x</h1>");
  });
});
