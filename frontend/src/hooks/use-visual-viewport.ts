import { useEffect } from "react";
// Only viewport geometry is retained; never editor content or credentials.
export function useVisualViewport() {
  useEffect(() => {
    const viewport = window.visualViewport;
    const update = () => {
      document.documentElement.style.setProperty("--panel-viewport-height", `${viewport?.height || window.innerHeight}px`);
      document.documentElement.style.setProperty("--panel-viewport-top", `${viewport?.offsetTop || 0}px`);
    };
    update(); viewport?.addEventListener("resize", update); viewport?.addEventListener("scroll", update);
    window.addEventListener("resize", update);
    return () => { viewport?.removeEventListener("resize", update); viewport?.removeEventListener("scroll", update); window.removeEventListener("resize", update); };
  }, []);
}
