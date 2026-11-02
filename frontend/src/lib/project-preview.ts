// A preview runs code the model wrote, so it lives in a sandboxed frame with no
// access to the panel's origin. That frame cannot fetch the project's other
// files, so a page is assembled into one document before it goes in.

export type PreviewFile = { path: string; content?: string };

const entryNames = ["index.html", "public/index.html", "dist/index.html", "web/index.html", "frontend/index.html", "client/index.html", "static/index.html"];

export function previewEntry(files: PreviewFile[]) {
  const paths = files.map((file) => file.path);
  return entryNames.find((name) => paths.includes(name)) || paths.find((path) => /\.html?$/i.test(path)) || "";
}

// resolvePath reads a reference made from inside page against the project.
export function resolvePath(page: string, reference: string) {
  const clean = reference.split(/[?#]/, 1)[0];
  if (!clean || /^([a-z][a-z0-9+.-]*:|\/\/)/i.test(clean)) return "";
  const parts = clean.startsWith("/") ? [] : page.split("/").slice(0, -1);
  for (const part of clean.split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") {
      if (!parts.length) return "";
      parts.pop();
    } else parts.push(part);
  }
  return parts.join("/");
}

const navigation = `<script>document.addEventListener("click",function(e){var a=e.target&&e.target.closest&&e.target.closest("a[href]");if(!a)return;var h=a.getAttribute("href");if(!h||h.charAt(0)==="#"||/^[a-z][a-z0-9+.-]*:/i.test(h)||h.indexOf("//")===0)return;e.preventDefault();parent.postMessage({spPreview:h},"*")},true);<\/script>`;

function attribute(tag: string, name: string) {
  return new RegExp(`\\s${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s>]+))`, "i").exec(tag)?.slice(1).find((value) => value !== undefined) || "";
}

// buildPreview returns page as one document with its local stylesheets, scripts
// and SVG images inside it.
export function buildPreview(files: PreviewFile[], page: string) {
  const content = new Map(files.map((file) => [file.path, file.content || ""]));
  const local = (reference: string) => {
    const path = resolvePath(page, reference);
    return path && content.has(path) ? content.get(path)! : undefined;
  };
  let html = content.get(page) || "";
  html = html.replace(/<link\b[^>]*>/gi, (tag) => {
    if (!/rel\s*=\s*["']?stylesheet/i.test(tag)) return tag;
    const css = local(attribute(tag, "href"));
    return css === undefined ? tag : `<style>${css.replace(/<\/style/gi, "<\\/style")}</style>`;
  });
  html = html.replace(/<script\b([^>]*)>\s*<\/script\s*>/gi, (tag, attributes: string) => {
    const code = local(attribute(tag, "src"));
    if (code === undefined) return tag;
    const type = attribute(tag, "type");
    return `<script${type ? ` type="${type.replace(/"/g, "")}"` : ""}${/\bdefer\b/i.test(attributes) ? " data-deferred" : ""}>${code.replace(/<\/script/gi, "<\\/script")}</script>`;
  });
  html = html.replace(/<img\b[^>]*>/gi, (tag) => {
    const reference = attribute(tag, "src");
    if (!/\.svg$/i.test(reference.split(/[?#]/, 1)[0])) return tag;
    const svg = local(reference);
    return svg === undefined ? tag : tag.replace(reference, `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`);
  });
  return /<head[^>]*>/i.test(html) ? html.replace(/<head[^>]*>/i, (head) => head + navigation) : navigation + html;
}

export function formatSize(bytes: number) {
  return bytes < 1024 ? `${bytes} B` : bytes < 1 << 20 ? `${Math.ceil(bytes / 1024)} KB` : `${(bytes / (1 << 20)).toFixed(1)} MB`;
}
