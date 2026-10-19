export function absoluteDirectory(value: string) {
  return value.startsWith("/") || /^[a-z]:[\\/]/i.test(value) || /^\\\\[^\\]+\\[^\\]+/.test(value);
}
export function directoryCanonical(value: string) {
  const windows = /^[a-z]:[\\/]/i.test(value) || value.startsWith("\\\\");
  const path = windows ? value.replaceAll("\\", "/").toLowerCase() : value;
  return path.replace(/\/+$/, "") || "/";
}
export function directoryWithin(value: string, root: string) {
  if (!absoluteDirectory(value) || /(?:^|[\\/])\.\.(?:[\\/]|$)/.test(value)) return false;
  const path = directoryCanonical(value), base = directoryCanonical(root);
  return base === "/" ? value.startsWith("/") && !value.startsWith("//") : path === base || path.startsWith(base + "/");
}
export function directoryParent(value: string) {
  const windows = /^[a-z]:[\\/]/i.test(value) || value.startsWith("\\\\");
  const path = (windows ? value.replaceAll("\\", "/") : value).replace(/\/+$/, "");
  const anchor = windows && path.startsWith("//") ? /^\/\/[^/]+\/[^/]+/.exec(path)?.[0] || path : "";
  if (anchor && path === anchor) return path.replaceAll("/", "\\");
  const floor = /^[a-z]:/i.test(path) ? 2 : anchor.length;
  const index = path.lastIndexOf("/");
  const parent = index <= floor ? (windows && /^[a-z]:/i.test(path) ? path.slice(0, 2) + "/" : anchor || "/") : path.slice(0, index);
  return windows ? parent.replaceAll("/", "\\") : parent;
}
export function directoryJoin(root: string, parts: string[]) {
  const separator = /^[a-z]:[\\/]/i.test(root) || root.startsWith("\\\\") ? "\\" : "/";
  return root.replace(/[\\/]+$/, "") + separator + parts.join(separator);
}
