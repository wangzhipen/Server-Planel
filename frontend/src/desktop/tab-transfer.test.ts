import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
const fixture = vi.hoisted(() => ({ listeners: new Set<(event: Record<string, unknown>) => void>(), posts: [] as Record<string, unknown>[], handoff: vi.fn((path: string, _id: string) => path), cancel: vi.fn() }));
vi.mock("@/desktop/native", () => ({ onNativeEvent: (listener: (event: Record<string, unknown>) => void) => { fixture.listeners.add(listener); return () => fixture.listeners.delete(listener); } }));
vi.mock("@/lib/desktop", () => ({ desktopPost: (post: Record<string, unknown>) => fixture.posts.push(post) }));
vi.mock("@/lib/terminal-handoff", () => ({ announceHandoff: fixture.handoff, cancelHandoff: fixture.cancel }));
import { moveTabToWindow } from "./tab-transfer";
const emit = (event: Record<string, unknown>) => [...fixture.listeners].forEach((listener) => listener(event));
beforeEach(() => {
  vi.useFakeTimers(); vi.clearAllMocks(); fixture.posts = []; fixture.listeners.clear();
  vi.stubGlobal("window", { setTimeout, dispatchEvent: vi.fn() });
});
afterEach(() => { vi.runAllTimers(); vi.useRealTimers(); });
describe("detached window handoff", () => {
  it("keeps source and shells when native refuses the ninth window", () => {
    const close = vi.fn(); moveTabToWindow("/app/hosts/h/terminal", close);
    expect(fixture.handoff).not.toHaveBeenCalled();
    emit({ t: "windowPrepared", id: fixture.posts[0].id, ok: false });
    expect(close).not.toHaveBeenCalled(); expect(fixture.handoff).not.toHaveBeenCalled();
  });
  it("hands off only to the reserved ID and closes after commit acknowledgment", () => {
    const close = vi.fn(); moveTabToWindow("/app/hosts/h/terminal", close);
    const id = fixture.posts[0].id;
    emit({ t: "windowPrepared", id: "dother", ok: true });
    expect(fixture.handoff).not.toHaveBeenCalled();
    emit({ t: "windowPrepared", id, ok: true });
    expect(fixture.handoff).toHaveBeenCalledWith("/app/hosts/h/terminal", id);
    expect(fixture.posts[1]).toMatchObject({ t: "windowCommit", id, path: "/hosts/h/terminal" });
    expect(close).not.toHaveBeenCalled();
    emit({ t: "windowOpened", id, ok: true });
    expect(close).toHaveBeenCalledOnce();
  });
  it("retains source and cancels handoff if commit fails", () => {
    const close = vi.fn(); moveTabToWindow("/app/hosts/h/terminal", close);
    const id = fixture.posts[0].id;
    emit({ t: "windowPrepared", id, ok: true }); emit({ t: "windowOpened", id, ok: false });
    expect(close).not.toHaveBeenCalled(); expect(fixture.cancel).toHaveBeenCalledWith("/app/hosts/h/terminal", id);
  });
  it("does not release a source when the native bridge times out", () => {
    const close = vi.fn(); moveTabToWindow("/app/hosts/h/terminal", close);
    vi.advanceTimersByTime(10_001);
    expect(close).not.toHaveBeenCalled(); expect(fixture.handoff).not.toHaveBeenCalled(); expect(fixture.listeners.size).toBe(0);
  });
});
