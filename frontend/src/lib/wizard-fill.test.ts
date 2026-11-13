import { describe, expect, it, vi } from "vitest";

vi.mock("@/i18n", () => ({ definePageMessages: () => undefined, useI18n: () => ({ t: (key: string) => key, language: "zh-CN" }) }));

import { wizardFields } from "@/components/ai-entry/wizard-assist";
import { fillDatabase, fillDeploy, fillSite, fillVM } from "./wizard-fill";

describe("wizard fill", () => {
  it("reads only plain fields", () => {
    expect(wizardFields('{"name":"blog","n":2,"ok":true,"nested":{"a":1},"list":[1]}')).toEqual({ name: "blog", n: 2, ok: true });
    expect(wizardFields("[1]")).toEqual({});
    expect(wizardFields("not json")).toEqual({});
  });

  it("fills a site within the wizard's own choices", () => {
    const draft = { domain: "", mode: "static", root: "/var/www/", rootTouched: false, proxy: "http://127.0.0.1:3000", port: "80", backup: true };
    const site = fillSite(draft, { domain: "blog.example.com", mode: "php", port: 8080, backup: false }, ["static", "proxy"], "C:/www/");
    expect(site).toMatchObject({ domain: "blog.example.com", mode: "static", root: "C:/www/blog.example.com", port: "8080", backup: false });
  });

  it("never sets a database password and keeps unknown privileges out", () => {
    const draft = { name: "", user: { name: "", password: "", permission: "ALL PRIVILEGES" }, backup: true };
    const filled = fillDatabase(draft, { name: "blog", user: "blog_app", permission: "SUPER", password: "x" }, ["ALL PRIVILEGES", "SELECT"]);
    expect(filled).toEqual({ name: "blog", user: { name: "blog_app", password: "", permission: "ALL PRIVILEGES" }, backup: true });
  });

  it("keeps a machine within this computer and its images", () => {
    expect(fillVM({ name: "k8s", count: 30, image: "windows-11", cpus: 16, memoryMb: 65536, start: false }, ["ubuntu-24.04"], { cpus: 8, memoryMb: 15000 })).toEqual({ name: "k8s", count: 10, cpus: 8, memoryMb: 15000, start: false });
  });

  it("leaves an existing app's name alone", () => {
    const app = { name: "web", repo: "", branch: "main", dir: "", build: "", deploy: "", healthUrl: "", healthSeconds: 60, keep: 5 };
    expect(fillDeploy(app, { name: "other", repo: "https://github.com/team/web.git", deploy: "pm2 restart web", keep: 3 }, true)).toMatchObject({ name: "web", repo: "https://github.com/team/web.git", deploy: "pm2 restart web", keep: 3 });
    expect(fillDeploy(app, { name: "other" }, false).name).toBe("other");
  });
});
