import { beforeEach, describe, expect, it, vi } from "vitest";
import { offlinePackageAvailable, resetOfflinePackageProbe } from "@/lib/desktop-offline";

describe("offline package link", () => {
  beforeEach(() => resetOfflinePackageProbe());

  it("is offered only when the panel serves the file", async () => {
    const missing = vi.fn(async () => new Response(null, { status: 404 }));
    expect(await offlinePackageAvailable(missing as unknown as typeof fetch)).toBe(false);
    expect(missing).toHaveBeenCalledWith("/desktop/ServerPanel-offline.zip", expect.objectContaining({ method: "HEAD" }));
  });

  it("asks again after a failed probe, and once after a found one", async () => {
    const broken = vi.fn(async () => { throw new Error("offline"); });
    expect(await offlinePackageAvailable(broken as unknown as typeof fetch)).toBe(false);
    await Promise.resolve();
    const found = vi.fn(async () => new Response(null, { status: 200 }));
    expect(await offlinePackageAvailable(found as unknown as typeof fetch)).toBe(true);
    expect(await offlinePackageAvailable(found as unknown as typeof fetch)).toBe(true);
    expect(found).toHaveBeenCalledTimes(1);
  });
});
