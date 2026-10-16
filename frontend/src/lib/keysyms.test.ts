import { describe, expect, it } from "vitest";
import { textKeysyms } from "./keysyms";

describe("textKeysyms", () => {
  it("maps Latin-1, Unicode, line breaks and tabs", () => {
    expect(textKeysyms("aZ1!")).toEqual([0x61, 0x5a, 0x31, 0x21]);
    expect(textKeysyms("é")).toEqual([0xe9]);
    expect(textKeysyms("中")).toEqual([0x01000000 + 0x4e2d]);
    expect(textKeysyms("a\r\nb\tc")).toEqual([0x61, 0xff0d, 0x62, 0xff09, 0x63]);
    expect(textKeysyms("\u0007x")).toEqual([0x78]);
  });
});
