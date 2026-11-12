/** Text in another encoding: the file channel sends the raw bytes of a read
 * that is not valid UTF-8, and the editor finds the encoding here. */
export type Decoded = { text: string; encoding: string };

const candidates = ["gb18030", "big5", "shift_jis", "euc-kr"];

export function base64Bytes(value: string): Uint8Array {
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index++) bytes[index] = binary.charCodeAt(index);
  return bytes;
}

function tryDecode(encoding: string, bytes: Uint8Array, complete: boolean): string | null {
  // A read that stopped mid-file may cut the last character in two.
  for (let cut = 0; cut <= (complete ? 0 : 3) && cut < bytes.length; cut++) {
    try {
      return new TextDecoder(encoding, { fatal: true }).decode(bytes.subarray(0, bytes.length - cut));
    } catch { /* next */ }
  }
  return null;
}

/** The text and its encoding, or null for binary data. */
export function decodeText(bytes: Uint8Array, complete: boolean): Decoded | null {
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) {
    const text = tryDecode("utf-16le", bytes.subarray(2), complete);
    return text === null ? null : { text, encoding: "utf-16le" };
  }
  if (bytes.length >= 2 && bytes[0] === 0xfe && bytes[1] === 0xff) {
    const text = tryDecode("utf-16be", bytes.subarray(2), complete);
    return text === null ? null : { text, encoding: "utf-16be" };
  }
  if (bytes.includes(0)) return null;
  const utf8 = tryDecode("utf-8", bytes, complete);
  if (utf8 !== null) return { text: utf8, encoding: "utf-8" };
  for (const encoding of candidates) {
    const text = tryDecode(encoding, bytes, complete);
    if (text !== null) return { text, encoding };
  }
  return null;
}

/** The tail of a file starts mid-line; drop the partial first line. */
export function dropPartialFirstLine(text: string): string {
  const index = text.indexOf("\n");
  return index >= 0 && index < text.length - 1 ? text.slice(index + 1) : text;
}
