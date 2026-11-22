import { describe, expect, it } from "vitest";
import { fileFromDataURL } from "@/lib/data-url-file";

describe("fileFromDataURL", () => {
  it("decodes a base64 data URL", async () => {
    const file = fileFromDataURL("data:image/png;base64,iVBORw0=", "a.png", "");
    expect(file?.type).toBe("image/png");
    expect(file?.name).toBe("a.png");
    expect(new Uint8Array(await file!.arrayBuffer())[1]).toBe(0x50);
  });
  it("refuses anything else", () => {
    expect(fileFromDataURL("data:text/plain,hi", "a", "")).toBeNull();
    expect(fileFromDataURL("data:image/png;base64,***", "a", "")).toBeNull();
  });
});
