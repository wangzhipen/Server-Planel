/* Prints one element of the page (a report) without the sidebar, header or
   scroll containers around it: a hidden frame gets the page's styles, the
   theme and a copy of the element, and prints that. Controls marked
   data-print-hide are left out. */
import { paperColors } from "@/lib/color-values";

export function printElement(element: HTMLElement | null, title: string) {
  if (!element) return;
  const frame = document.createElement("iframe");
  frame.setAttribute("aria-hidden", "true");
  frame.style.cssText = "position:fixed;right:0;bottom:0;width:0;height:0;border:0;visibility:hidden";
  document.body.appendChild(frame);
  const doc = frame.contentDocument;
  const view = frame.contentWindow;
  if (!doc || !view) {
    frame.remove();
    window.print();
    return;
  }
  doc.open();
  doc.write("<!doctype html><html><head><meta charset=\"utf-8\"></head><body></body></html>");
  doc.close();
  doc.title = title;
  doc.documentElement.className = document.documentElement.className;
  for (const [name, value] of Object.entries(document.documentElement.dataset)) if (value !== undefined) doc.documentElement.dataset[name] = value;
  // Paper is white: print in the light theme whatever the screen uses.
  doc.documentElement.classList.remove("dark");
  doc.documentElement.style.colorScheme = "light";
  if (doc.documentElement.dataset.theme) doc.documentElement.dataset.theme = "light";
  const styles = Array.from(document.querySelectorAll<HTMLElement>("link[rel=stylesheet], style"));
  for (const node of styles) doc.head.appendChild(doc.importNode(node, true));
  const style = doc.createElement("style");
  style.textContent = `@page{margin:14mm}body{background:${paperColors.paper};padding:0;margin:0}[data-print-hide]{display:none!important}*{overflow:visible!important}`;
  doc.head.appendChild(style);
  const copy = doc.importNode(element, true) as HTMLElement;
  doc.body.appendChild(copy);
  let printed = false;
  const run = () => {
    if (printed) return;
    printed = true;
    view.focus();
    view.print();
    window.setTimeout(() => frame.remove(), 1000);
  };
  const links = Array.from(doc.querySelectorAll<HTMLLinkElement>("link[rel=stylesheet]"));
  let waiting = links.length;
  if (!waiting) return void window.setTimeout(run, 50);
  for (const link of links) link.addEventListener("load", () => { waiting -= 1; if (!waiting) run(); }, { once: true });
  window.setTimeout(run, 1500);
}
