import { describe, expect, it } from "vitest";
import { notesBetween, releaseOf, type ChangelogEntry } from "./changelog";
import { shouldPromptUpdate, sortNoteItems } from "@/desktop/update-dialog";

const entries: ChangelogEntry[] = [
  { release: 327, date: "d", items: [{ area: "panel", zh: "a", en: "a" }, { area: "client", zh: "b", en: "b" }] },
  { release: 326, date: "d", items: [{ area: "agent", zh: "c", en: "c" }] },
  { release: 318, date: "d", items: [{ area: "agent", zh: "e", en: "e" }] },
];

describe("changelog", () => {
  it("reads release numbers from panel, Agent and client versions", () => {
    expect(releaseOf("v1.1.0-16fd5c87-r325")).toBe(325);
    expect(releaseOf("v1.1.0-a4ce80a-r134+90a68811f3")).toBe(134);
    expect(releaseOf("2.0.326")).toBe(326);
    expect(releaseOf("2.0")).toBe(0);
    expect(releaseOf(undefined)).toBe(0);
  });

  it("keeps one area between two releases", () => {
    expect(notesBetween(entries, 318, 327, "agent").map((entry) => entry.release)).toEqual([326]);
    expect(notesBetween(entries, 300, 0, "agent").map((entry) => entry.release)).toEqual([326, 318]);
    expect(notesBetween(entries, 327, 327, "agent")).toEqual([]);
  });

  it("lists the client's own changes first", () => {
    expect(sortNoteItems(entries[0]).map((item) => item.area)).toEqual(["client", "panel"]);
  });
});

describe("new client version prompt", () => {
  it("opens once for each version on offer", () => {
    expect(shouldPromptUpdate("available", "2.0.348", null)).toBe(true);
    expect(shouldPromptUpdate("available", "2.0.348", "2.0.348")).toBe(false);
    expect(shouldPromptUpdate("available", "2.0.349", "2.0.348")).toBe(true);
    expect(shouldPromptUpdate("latest", "2.0.348", null)).toBe(false);
    expect(shouldPromptUpdate("downloading", "2.0.348", null)).toBe(false);
    expect(shouldPromptUpdate("available", "", null)).toBe(false);
  });
});
