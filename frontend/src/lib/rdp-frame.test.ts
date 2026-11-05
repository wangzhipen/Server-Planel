import { expect, it } from "vitest";
import { observeRDPFrame } from "./rdp-frame";

it("RDP requires visible drawing and completed flush, not resize, sync or cursor buffers", () => {
  let frames = 0;
  let finish!: () => void;
  const tunnel = { oninstruction: (_opcode: string, _args: string[]) => {} };
  const detach = observeRDPFrame(tunnel, { getWidth: () => 20, getHeight: () => 20, flush: callback => { finish = callback; } }, () => frames++);
  tunnel.oninstruction("size", ["0", "20", "20"]); tunnel.oninstruction("sync", ["1"]);
  expect(frames).toBe(0); expect(finish).toBeUndefined();
  tunnel.oninstruction("png", ["12", "-1", "0", "0", "cursor"]); tunnel.oninstruction("sync", ["2"]);
  expect(finish).toBeUndefined();
  tunnel.oninstruction("cfill", ["12", "0", "0", "0", "0", "255"]); tunnel.oninstruction("sync", ["3"]);
  expect(frames).toBe(0); finish(); expect(frames).toBe(1);
  tunnel.oninstruction("sync", ["4"]); expect(frames).toBe(1);
  detach();
});
