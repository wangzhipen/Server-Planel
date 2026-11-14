// Keyboard use of the tab strip (plan C15): arrows, Home and End move between
// tabs, Delete closes one, and the menu key opens its menu.

export type TabKeyAction = { kind: "move"; index: number } | { kind: "close" } | { kind: "menu" } | null;

export function tabKeyAction(key: string, shift: boolean, index: number, count: number): TabKeyAction {
  if (count <= 0 || index < 0) return null;
  switch (key) {
    case "ArrowRight":
      return { kind: "move", index: (index + 1) % count };
    case "ArrowLeft":
      return { kind: "move", index: (index - 1 + count) % count };
    case "Home":
      return { kind: "move", index: 0 };
    case "End":
      return { kind: "move", index: count - 1 };
    case "Delete":
      return count > 1 ? { kind: "close" } : null;
    case "ContextMenu":
      return { kind: "menu" };
    case "F10":
      return shift ? { kind: "menu" } : null;
    default:
      return null;
  }
}
