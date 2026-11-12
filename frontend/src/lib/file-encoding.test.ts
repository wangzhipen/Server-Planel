import { describe, expect, it } from "vitest";
import { base64Bytes, decodeText, dropPartialFirstLine } from "./file-encoding";

describe("file encoding", () => {
  it("finds GBK text", () => {
    expect(decodeText(new Uint8Array([0xc4, 0xe3, 0xba, 0xc3]), true)).toEqual({ text: "你好", encoding: "gb18030" });
  });
  it("keeps UTF-8 cut in the middle of a character when the read is partial", () => {
    const bytes = new TextEncoder().encode("配置");
    expect(decodeText(bytes.subarray(0, 5), false)).toEqual({ text: "配", encoding: "utf-8" });
  });
  it("reads UTF-16 with a byte order mark", () => {
    expect(decodeText(new Uint8Array([0xff, 0xfe, 0x41, 0x00, 0x42, 0x00]), true)).toEqual({ text: "AB", encoding: "utf-16le" });
  });
  it("refuses binary data", () => {
    expect(decodeText(new Uint8Array([0x7f, 0x45, 0x4c, 0x46, 0x00, 0x01]), true)).toBeNull();
  });
  it("decodes base64 and trims a partial first line", () => {
    expect(Array.from(base64Bytes("xOO6ww=="))).toEqual([0xc4, 0xe3, 0xba, 0xc3]);
    expect(dropPartialFirstLine("ial line\nnext\nlast")).toBe("next\nlast");
    expect(dropPartialFirstLine("single")).toBe("single");
  });
});
