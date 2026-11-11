import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { APP_ROUTES } from "@/app/routes";
import { SETTINGS_HELP_SECTIONS, helpAnchors, helpSection, helpTopicFor, helpTopicForRoute } from "./help-topics";

const manual = path.resolve(__dirname, "../../../docs/manual");
const chapter = (doc: string) => fs.readFileSync(path.join(manual, `${doc}.md`), "utf8");

describe("in-page help", () => {
  it("has a manual section for every page", () => {
    expect(APP_ROUTES.length).toBeGreaterThanOrEqual(36);
    for (const route of APP_ROUTES) {
      const topic = helpTopicForRoute(route.key);
      expect(topic, route.key).toBeTruthy();
      const section = helpSection(chapter(topic!.doc), topic!.anchor);
      expect(section.title, `${route.key} → ${topic!.doc}#${topic!.anchor}`).not.toBe("");
      expect(section.body.length, `${route.key} has an empty section`).toBeGreaterThan(20);
    }
  });

  it("has a section for every settings area", () => {
    const anchors = helpAnchors(chapter("settings"));
    for (const section of SETTINGS_HELP_SECTIONS) expect(anchors, section).toContain(`settings-${section}`);
  });

  it("never defines an anchor twice", () => {
    const seen = new Set<string>();
    for (const file of fs.readdirSync(manual).filter((name) => name.endsWith(".md"))) {
      for (const anchor of helpAnchors(fs.readFileSync(path.join(manual, file), "utf8"))) {
        expect(seen.has(anchor), `${anchor} in ${file}`).toBe(false);
        seen.add(anchor);
      }
    }
  });

  it("finds the topic from the address", () => {
    expect(helpTopicFor("/app/alerts")).toEqual({ doc: "monitoring", anchor: "alerts" });
    expect(helpTopicFor("/app/settings/notifications")).toEqual({ doc: "settings", anchor: "settings-notifications" });
    expect(helpTopicFor("/app/settings/unknown")).toEqual({ doc: "settings", anchor: "settings" });
    expect(helpTopicFor("/app/setup")).toEqual({ doc: "settings", anchor: "settings-system" });
  });

  it("cuts one section out of a chapter", () => {
    const markdown = "# Book\n\n## One {#one}\n\ntext one\n\n### Detail\n\nmore\n\n## Two {#two}\n\ntext two\n";
    expect(helpSection(markdown, "one")).toEqual({ title: "One", body: "text one\n\n### Detail\n\nmore" });
    expect(helpSection(markdown, "two")).toEqual({ title: "Two", body: "text two" });
    expect(helpSection(markdown, "three")).toEqual({ title: "", body: "" });
  });
});
