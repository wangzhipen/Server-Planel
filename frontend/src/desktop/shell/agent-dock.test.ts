import { afterEach, describe, expect, it } from "vitest";
import { clampDockWidth, contextLabel, detachedPath, DOCK_MAX, DOCK_MIN } from "@/desktop/shell/agent-dock";
import { livePageContext, pageContext, pinPageContext, pinnedPageContext, setPageRoute } from "@/lib/page-context";

const hostName = (id?: string) => (id === "h1" ? "web01" : id || "");

describe("Agent panel", () => {
  afterEach(() => pinPageContext(null));

  it("keeps its width between the minimum and half the window", () => {
    expect(clampDockWidth(100, 1600)).toBe(DOCK_MIN);
    expect(clampDockWidth(5000, 3000)).toBe(DOCK_MAX);
    expect(clampDockWidth(700, 1000)).toBe(500);
    expect(clampDockWidth(Number.NaN, 1600)).toBe(400);
    // A window narrower than twice the minimum still gets the minimum.
    expect(clampDockWidth(400, 500)).toBe(DOCK_MIN);
  });

  it("moves to its own window on the open conversation", () => {
    expect(detachedPath("")).toBe("/ai");
    expect(detachedPath("c 1/2")).toBe("/ai?conversation=c%201%2F2");
  });

  it("names what it follows in one short line", () => {
    expect(contextLabel({ route: "/hosts/h1/files", title: "files", hostId: "h1", object: { type: "file", name: "nginx.conf" } }, hostName)).toBe("file nginx.conf · web01");
    expect(contextLabel({ route: "/overview", title: "overview" }, hostName)).toBe("overview");
    expect(contextLabel({}, hostName)).toBe("");
  });

  it("a pinned context stays while the tabs change, and unpinning follows the tab again", () => {
    setPageRoute({ route: "/hosts/h1/terminal", title: "terminal", hostId: "h1" });
    pinPageContext(livePageContext());
    setPageRoute({ route: "/overview", title: "overview" });
    expect(pageContext()).toMatchObject({ route: "/hosts/h1/terminal", hostId: "h1" });
    expect(livePageContext()).toMatchObject({ route: "/overview" });
    pinPageContext(null);
    expect(pinnedPageContext()).toBeNull();
    expect(pageContext()).toMatchObject({ route: "/overview" });
  });

  it("pins a copy, not the live object", () => {
    const live = { route: "/a", filters: { state: "running" } };
    pinPageContext(live);
    live.filters.state = "stopped";
    expect(pageContext().filters).toEqual({ state: "running" });
  });
});
