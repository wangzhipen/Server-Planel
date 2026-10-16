/** X11 keysyms that type `text` one character at a time (VNC and RDP both
 * take X11 keysyms). Line breaks become Return, tabs Tab; other control
 * characters are dropped. Characters beyond Latin-1 use the Unicode keysym
 * range (0x01000000 + code point). */
export function textKeysyms(text: string): number[] {
  const keys: number[] = [];
  for (const character of text.replace(/\r\n?/g, "\n")) {
    const code = character.codePointAt(0) ?? 0;
    if (character === "\n") keys.push(0xff0d);
    else if (character === "\t") keys.push(0xff09);
    else if (code < 0x20 || code === 0x7f) continue;
    else if (code <= 0xff) keys.push(code);
    else keys.push(0x01000000 + code);
  }
  return keys;
}
