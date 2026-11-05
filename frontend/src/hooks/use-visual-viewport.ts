import { useEffect } from "react";
// Only viewport geometry is retained; never editor content or credentials.
export function useVisualViewport() {
  useEffect(() => {
    const viewport = window.visualViewport;
    const update = () => {
      document.documentElement.style.setProperty("--panel-viewport-height", `calc(${viewport?.height || window.innerHeight}px - var(--panel-frame-top, 0px))`);
      document.documentElement.style.setProperty("--panel-viewport-top", `calc(${viewport?.offsetTop || 0}px + var(--panel-frame-top, 0px))`);
    };
    update(); viewport?.addEventListener("resize", update); viewport?.addEventListener("scroll", update);
    window.addEventListener("resize", update);
    return () => { viewport?.removeEventListener("resize", update); viewport?.removeEventListener("scroll", update); window.removeEventListener("resize", update); };
  }, []);
}
