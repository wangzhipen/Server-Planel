import { describe, expect, it } from "vitest";
import { fillPrompt, filterPrompts, slashQuery, type SavedPrompt } from "./ai-prompts";

const prompt = (title: string, body: string): SavedPrompt => ({ id: title, title, body, shared: false, variables: [], updatedAt: "", uses: 0 });

describe("saved prompts", () => {
  it("opens the list only for a leading slash word", () => {
    expect(slashQuery("/")).toBe("");
    expect(slashQuery("/nginx")).toBe("nginx");
    expect(slashQuery("/nginx slow")).toBeNull();
    expect(slashQuery("check /var/log")).toBeNull();
    expect(slashQuery("")).toBeNull();
  });

  it("filters by title and text", () => {
    const list = [prompt("Nginx 排查", "看看 nginx"), prompt("磁盘", "df -h"), prompt("other", "something about NGINX")];
    expect(filterPrompts(list, "nginx").map((item) => item.id)).toEqual(["Nginx 排查", "other"]);
    expect(filterPrompts(list, "").length).toBe(3);
  });

  it("fills placeholders and leaves empty ones", () => {
    expect(fillPrompt("检查 {{主机}} 的 {{ 服务 }}，再看 {{主机}}", { 主机: "web01" })).toBe("检查 web01 的 {{ 服务 }}，再看 web01");
  });
});
