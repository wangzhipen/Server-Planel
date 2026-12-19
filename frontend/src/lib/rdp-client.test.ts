import { describe, expect, it } from "vitest";
import { createPointerCoalescer, rdpPhysicalSize } from "@/lib/rdp-client";

describe("rdpPhysicalSize", () => {
  it("keeps 1x 1080p dimensions aligned to even pixels at 96 DPI", () => {
    expect(rdpPhysicalSize(1921, 1081, 1)).toEqual({ width: 1920, height: 1080, dpi: 96 });
  });

  it("scales 2x Retina 4K viewport to native 3840x2160 at 192 DPI without blur", () => {
    expect(rdpPhysicalSize(1920, 1080, 2)).toEqual({ width: 3840, height: 2160, dpi: 192 });
  });

  it("clamps 3x HiDPI dimensions to 4K UHD and 288 DPI", () => {
    expect(rdpPhysicalSize(1600, 900, 3)).toEqual({ width: 3840, height: 2160, dpi: 288 });
  });

  it("enforces minimum bounds for tiny containers", () => {
    expect(rdpPhysicalSize(400, 300, 1)).toEqual({ width: 800, height: 600, dpi: 96 });
  });
});

describe("createPointerCoalescer", () => {
  it("coalesces multiple mousemove events within one frame into the latest state", () => {
    const sent: unknown[] = [];
    const scheduled: Array<{ id: number; cb: () => void }> = [];
    let nextId = 1;
    const coalescer = createPointerCoalescer(
      (state) => sent.push(state),
      (cb) => {
        const id = nextId++;
        scheduled.push({ id, cb });
        return id;
      },
      () => undefined,
    );

    coalescer.move({ x: 10, y: 10 });
    coalescer.move({ x: 20, y: 25 });
    coalescer.move({ x: 35, y: 40 });
    expect(sent).toEqual([]);
    expect(scheduled).toHaveLength(1);

    scheduled[0].cb();
    expect(sent).toEqual([{ x: 35, y: 40 }]);
  });

  it("delivers button events immediately and cancels stale queued moves", () => {
    const sent: unknown[] = [];
    const cancelled: number[] = [];
    const scheduled: Array<{ id: number; cb: () => void }> = [];
    let nextId = 1;
    const coalescer = createPointerCoalescer(
      (state) => sent.push(state),
      (cb) => {
        const id = nextId++;
        scheduled.push({ id, cb });
        return id;
      },
      (id) => cancelled.push(id),
    );

    coalescer.move({ x: 100, y: 100 });
    coalescer.button({ x: 102, y: 101, left: true });
    expect(sent).toEqual([{ x: 102, y: 101, left: true }]);
    expect(cancelled).toEqual([1]);

    // Even if a mock frame callback still fires later, nothing stale is sent.
    scheduled[0].cb();
    expect(sent).toEqual([{ x: 102, y: 101, left: true }]);
  });

  it("drops pending moves on cancel", () => {
    const sent: unknown[] = [];
    const cancelled: number[] = [];
    const scheduled: Array<{ id: number; cb: () => void }> = [];
    const coalescer = createPointerCoalescer(
      (state) => sent.push(state),
      (cb) => {
        scheduled.push({ id: 7, cb });
        return 7;
      },
      (id) => cancelled.push(id),
    );

    coalescer.move({ x: 5, y: 5 });
    coalescer.cancel();
    expect(cancelled).toEqual([7]);
    scheduled[0].cb();
    expect(sent).toEqual([]);
  });
});
