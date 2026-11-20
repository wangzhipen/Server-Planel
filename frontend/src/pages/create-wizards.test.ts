import { describe, expect, it } from "vitest";
import { databaseNameProblem, databaseUserProblem } from "@/pages/database-create-wizard";
import { draftError, draftFor } from "@/pages/operations/site-form";

const tx = (_zh: string, en: string, values?: Record<string, string | number>) => en.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key] ?? ""));

describe("database wizard checks", () => {
  it("takes letters, digits and underscores only", () => {
    expect(databaseNameProblem("blog_2", [], tx)).toBeUndefined();
    expect(databaseNameProblem("  blog  ", [], tx)).toBeUndefined();
    expect(databaseNameProblem("blog-2", [], tx)).toMatch(/letters, digits and underscores/);
    expect(databaseNameProblem("", [], tx)).toBeDefined();
    expect(databaseNameProblem("x".repeat(65), [], tx)).toBeDefined();
  });
  it("refuses a name that is already there, in any case", () => {
    expect(databaseNameProblem("Blog", ["blog", "shop"], tx)).toBe("There is already a database called Blog");
  });
  it("needs no user, but a user needs a valid name and a password of six or more", () => {
    expect(databaseUserProblem({ name: "", password: "", permission: "ALL PRIVILEGES" }, tx)).toBeUndefined();
    expect(databaseUserProblem({ name: "app", password: "secret1", permission: "ALL PRIVILEGES" }, tx)).toBeUndefined();
    expect(databaseUserProblem({ name: "app user", password: "secret1", permission: "ALL PRIVILEGES" }, tx)).toBeDefined();
    expect(databaseUserProblem({ name: "app", password: "12345", permission: "ALL PRIVILEGES" }, tx)).toMatch(/6 characters/);
  });
});

describe("site wizard checks", () => {
  it("starts a new site as a static site under the host's web root", () => {
    expect(draftFor(undefined, "C:/www/")).toMatchObject({ mode: "static", root: "C:/www/", port: "80", backup: true });
  });
  it("checks the domain, port, root and proxy target", () => {
    const draft = { ...draftFor(), domain: "example.com", root: "/var/www/example.com" };
    expect(draftError(draft, tx)).toBe("");
    expect(draftError({ ...draft, domain: "bad domain" }, tx)).toMatch(/valid domain/);
    expect(draftError({ ...draft, port: "70000" }, tx)).toMatch(/1-65535/);
    expect(draftError(draft, tx, false, [draft.domain.toUpperCase()], "already exists")).toBe("already exists");
    expect(draftError({ ...draft, root: "var/www" }, tx)).toMatch(/absolute path/);
    expect(draftError({ ...draft, mode: "proxy", proxy: "127.0.0.1:3000" }, tx)).toMatch(/http:\/\//);
    expect(draftError({ ...draft, mode: "proxy", proxy: "http://127.0.0.1:3000" }, tx)).toBe("");
  });
  it("wants a drive path for a static site on Windows", () => {
    const draft = { ...draftFor(undefined, "C:/www/"), domain: "example.com", root: "/var/www/example.com" };
    expect(draftError(draft, tx, true)).toMatch(/drive path/);
    expect(draftError({ ...draft, root: "C:/www/example.com" }, tx, true)).toBe("");
  });
});
