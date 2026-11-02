// What the client can register as a system-wide shortcut. desktop/hotkeys.go
// checks the same rules.

type KeyPress = Pick<KeyboardEvent, "code" | "ctrlKey" | "altKey" | "shiftKey" | "metaKey">;

function keyName(code: string) {
  if (/^Key[A-Z]$/.test(code)) return code.slice(3);
  if (/^Digit[0-9]$/.test(code)) return code.slice(5);
  if (/^F([1-9]|1[0-9]|2[0-4])$/.test(code)) return code;
  if (code === "Space") return "Space";
  return "";
}

/**
 * The shortcut a key press spells: "" while only modifiers are down, null for a
 * combination that can't be used. Everyday keys take two modifiers, function keys one.
 */
export function hotkeyFromEvent(event: KeyPress): string | null {
  if (/^(Control|Alt|Shift|Meta)(Left|Right)$/.test(event.code)) return "";
  const key = keyName(event.code);
  if (!key) return null;
  const mods = [event.ctrlKey && "Ctrl", event.altKey && "Alt", event.shiftKey && "Shift", event.metaKey && "Win"].filter(Boolean) as string[];
  if (mods.length < (/^F\d/.test(key) ? 1 : 2)) return null;
  return [...mods, key].join("+");
}
