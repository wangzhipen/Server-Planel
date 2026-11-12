import { useEffect, useRef, type HTMLAttributes, type MouseEvent as ReactMouseEvent } from "react";
import { desktopPost } from "@/lib/desktop";
import { useI18n } from "@/i18n";
import { useNativeState } from "@/desktop/native";
import { PlainButton } from "@/components/ui/plain-button";

/** Mouse handling that makes an element behave as the window's title bar. */
export function dragHandlers(): Pick<HTMLAttributes<HTMLElement>, "onMouseDown" | "onContextMenu"> {
  return {
    onMouseDown: (event: ReactMouseEvent) => {
      if (event.button !== 0 || event.target !== event.currentTarget) return;
      if (event.detail >= 2) desktopPost({ t: "max" });
      else desktopPost({ t: "drag" });
    },
    onContextMenu: (event: ReactMouseEvent) => {
      if (event.target !== event.currentTarget) return;
      event.preventDefault();
      event.stopPropagation();
      desktopPost({ t: "sysmenu", x: event.clientX, y: event.clientY });
    },
  };
}

/**
 * Every edge and corner of the window. The page fills the window up to its
 * frame, and what is left of the frame outside it is too thin to find.
 */
export function ResizeGrips() {
  const { maximized } = useNativeState();
  if (maximized) return null;
  const start = (edge: string) => (event: ReactMouseEvent) => {
    event.preventDefault();
    event.stopPropagation();
    desktopPost({ t: "resize", edge });
  };
  return <>{["n", "s", "w", "e", "nw", "ne", "sw", "se"].map((edge) => <div key={edge} data-edge={edge} className={`dt-grip dt-grip-${edge}`} onMouseDown={start(edge)} />)}</>;
}

export function WindowControls() {
  const { tx } = useI18n();
  const { maximized } = useNativeState();
  const closeRef = useRef<HTMLButtonElement>(null);
  // Snap Layouts' flyout is not available to a page; the button still behaves.
  useEffect(() => { closeRef.current?.setAttribute("tabindex", "-1"); }, []);
  return (
    <div className="dt-controls" role="group" aria-label={tx("窗口", "Window")}>
      <PlainButton type="button" tabIndex={-1} title={tx("最小化", "Minimize")} aria-label={tx("最小化", "Minimize")} onClick={() => desktopPost({ t: "min" })}>
        <svg viewBox="0 0 10 10" width="10" height="10" aria-hidden="true"><path d="M0 5h10" stroke="currentColor" /></svg>
      </PlainButton>
      <PlainButton type="button" tabIndex={-1} title={maximized ? tx("还原", "Restore") : tx("最大化", "Maximize")} aria-label={maximized ? tx("还原", "Restore") : tx("最大化", "Maximize")} onClick={() => desktopPost({ t: "max" })}>
        {maximized
          ? <svg viewBox="0 0 10 10" width="10" height="10" fill="none" stroke="currentColor" aria-hidden="true"><path d="M.5 2.5h7v7h-7zM2.5 2.5v-2h7v7h-2" /></svg>
          : <svg viewBox="0 0 10 10" width="10" height="10" fill="none" stroke="currentColor" aria-hidden="true"><path d="M.5.5h9v9h-9z" /></svg>}
      </PlainButton>
      <PlainButton ref={closeRef} type="button" className="dt-close" title={tx("关闭", "Close")} aria-label={tx("关闭", "Close")} onClick={() => desktopPost({ t: "close" })}>
        <svg viewBox="0 0 10 10" width="10" height="10" stroke="currentColor" aria-hidden="true"><path d="M.5.5l9 9M9.5.5l-9 9" /></svg>
      </PlainButton>
    </div>
  );
}
