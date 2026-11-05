type Instruction = (opcode: string, parameters: string[]) => void;
type Tunnel = { oninstruction: Instruction | null };
type Display = { flush(callback: () => void): void; getWidth(): number; getHeight(): number };

// A Guacamole sync can contain only a resize, and Client.onsync fires before
// asynchronous image decoding finishes. Require drawing onto a visible layer
// and a completed display flush, without treating a black image as empty.
export function observeRDPFrame(tunnel: Tunnel, display: Display, onFrame: () => void) {
  const original = tunnel.oninstruction;
  let active = true, drawing = false, waiting = false, finished = false;
  const drawingLayer: Record<string, number> = { cfill: 1, cstroke: 1, lfill: 1, lstroke: 1, jpeg: 1, png: 1, img: 2, copy: 6, transfer: 6, video: 1 };
  const wrapper: Instruction = (opcode, parameters) => {
    const index = drawingLayer[opcode];
    if (index !== undefined && Number(parameters[index]) >= 0 && parameters[index] !== "") drawing = true;
    original?.call(tunnel, opcode, parameters);
    if (opcode !== "sync" || !active || finished || waiting || !drawing) return;
    waiting = true;
    display.flush(() => {
      waiting = false;
      if (!active || finished || display.getWidth() <= 0 || display.getHeight() <= 0) return;
      finished = true;
      onFrame();
    });
  };
  tunnel.oninstruction = wrapper;
  return () => { active = false; if (tunnel.oninstruction === wrapper) tunnel.oninstruction = original; };
}
