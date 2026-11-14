import { describe, expect, it, vi } from "vitest";
import { lazyPage } from "./stale-bundle";

const Page = () => null;

describe("lazyPage preload", () => {
  it("fetches a page's code once however often it is asked", async () => {
    const loader = vi.fn(() => Promise.resolve({ default: Page }));
    const component = lazyPage(loader);
    component.preload();
    component.preload();
    await Promise.resolve();
    expect(loader).toHaveBeenCalledTimes(1);
  });
  it("forgets a failed preload so the next one tries again", async () => {
    const loader = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ default: Page });
    const component = lazyPage(loader as () => Promise<{ default: typeof Page }>);
    component.preload();
    await new Promise((resolve) => setTimeout(resolve, 0));
    component.preload();
    expect(loader).toHaveBeenCalledTimes(2);
  });
});
