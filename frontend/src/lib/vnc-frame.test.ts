import { describe, expect, it } from "vitest";
import { observeVNCFrame } from "./vnc-frame";

describe("VNC first frame", () => {
  it("counts a multi-rectangle update once after rendering and ignores resizing", async () => {
    let updates = 0;
    const rfb = {
      _FBU: { encoding: 7, width: 100, height: 100 },
      _handleRect: () => true,
      _framebufferUpdate: () => true,
      _display: { flush: () => Promise.resolve() },
    };
    const original = rfb._framebufferUpdate;
    const detach = observeVNCFrame(rfb, () => undefined, () => updates++);
    rfb._handleRect(); rfb._handleRect(); rfb._framebufferUpdate();
    await Promise.resolve(); expect(updates).toBe(1);
    rfb._FBU.encoding = -223; rfb._handleRect(); rfb._framebufferUpdate();
    await Promise.resolve(); expect(updates).toBe(1);
    detach(); expect(rfb._framebufferUpdate).toBe(original);
  });
  it("requires a complete drawing rectangle and render flush, including a black frame", async () => {
    let frames = 0, complete = false;
    let flush!: () => void;
    const renderer = new Promise<void>(resolve => { flush = resolve; });
    const rfb = { _FBU: { encoding: -223, width: 100, height: 100 }, _handleRect: () => complete, _display: { flush: () => renderer } };
    const detach = observeVNCFrame(rfb, () => frames++);
    complete = true; rfb._handleRect(); // Desktop resize is not image data.
    await Promise.resolve(); expect(frames).toBe(0);
    rfb._FBU.encoding = 0; complete = false; rfb._handleRect();
    await Promise.resolve(); expect(frames).toBe(0); // Incomplete network frame.
    complete = true; rfb._handleRect(); rfb._handleRect();
    await Promise.resolve(); expect(frames).toBe(0);
    flush(); await Promise.resolve(); await Promise.resolve();
    expect(frames).toBe(1); // No RGB test: black is a valid rendered frame.
    detach();
  });
});
