type FrameSource = {
  _FBU?: { encoding?: number; width?: number; height?: number };
  _handleRect?: () => boolean;
  _framebufferUpdate?: () => boolean;
  _display?: { flush(): Promise<void> };
};

// noVNC 1.7 exposes no public frame event. Observe its decoded drawing
// rectangles, then wait for rendering; a resize/allocated canvas is not a frame.
// This also accepts a legitimately black desktop without reading its pixels.
export function observeVNCFrame(source: unknown, onFrame: () => void, onUpdate?: () => void) {
  const rfb = source as FrameSource;
  const original = rfb._handleRect;
  if (!original || !rfb._display) throw new Error("VNC frame tracking is unavailable");
  let active = true;
  let observed = false;
  let drawingInUpdate = false;
  rfb._handleRect = function () {
    const rectangle = rfb._FBU;
    const drawing = rectangle && (rectangle.encoding ?? -1) >= 0 && (rectangle.width ?? 0) > 0 && (rectangle.height ?? 0) > 0;
    const complete = original.call(this);
    if (complete && drawing) drawingInUpdate = true;
    if (complete && drawing && !observed) { observed = true; queueMicrotask(() => {
      void rfb._display!.flush().then(() => { if (active) onFrame(); }).catch(() => undefined);
    }); }
    return complete;
  };
  const originalUpdate = rfb._framebufferUpdate;
  if (originalUpdate && onUpdate) rfb._framebufferUpdate = function () {
    const complete = originalUpdate.call(this);
    if (complete && drawingInUpdate) {
      drawingInUpdate = false;
      void rfb._display!.flush().then(() => { if (active) onUpdate(); }).catch(() => undefined);
    }
    return complete;
  };
  return () => { active = false; rfb._handleRect = original; if (originalUpdate) rfb._framebufferUpdate = originalUpdate; };
}
