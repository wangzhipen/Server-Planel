/** Keyboard movement shared by the list-like components (RadioGroup,
 * DropdownMenu, Combobox): arrows move to the next enabled item and wrap,
 * Home and End go to the first and last. Returns the new index, or null when
 * the key is not a movement key or nothing is enabled. */
export function moveIndex(
  key: string,
  current: number,
  enabled: boolean[],
  orientation: "vertical" | "horizontal" | "both" = "vertical",
): number | null {
  const count = enabled.length;
  if (!count || !enabled.some(Boolean)) return null;
  const forward = key === "ArrowDown" && orientation !== "horizontal" || key === "ArrowRight" && orientation !== "vertical";
  const backward = key === "ArrowUp" && orientation !== "horizontal" || key === "ArrowLeft" && orientation !== "vertical";
  if (key === "Home") return enabled.indexOf(true);
  if (key === "End") return enabled.lastIndexOf(true);
  if (!forward && !backward) return null;
  const step = forward ? 1 : -1;
  let index = current < 0 ? (forward ? -1 : count) : current;
  for (let tries = 0; tries < count; tries++) {
    index = (index + step + count) % count;
    if (enabled[index]) return index;
  }
  return null;
}

/** The first item whose label starts with the typed character, after the
 * current one (type-ahead in menus). */
export function typeAhead(char: string, current: number, labels: string[], enabled: boolean[]): number | null {
  if (char.length !== 1 || !/\S/.test(char)) return null;
  const lower = char.toLowerCase();
  for (let offset = 1; offset <= labels.length; offset++) {
    const index = (current + offset) % labels.length;
    if (enabled[index] && labels[index].trim().toLowerCase().startsWith(lower)) return index;
  }
  return null;
}
