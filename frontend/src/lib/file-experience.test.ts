import { describe, it, expect } from "vitest";
import { fileNameError, textReadError, MAX_TEXT_BYTES, runFileBatch } from "./file-experience";
describe("file safety and partial outcomes", () => {
 it("rejects traversal and invalid names without forbidding Unicode", () => { for (const name of ["", "..", "../x", "a/b", "a\\b", " x", "x\0"]) expect(fileNameError(name)).not.toBe(""); expect(fileNameError("测试文件.txt")).toBe(""); });
 it("does not expose truncated or binary content as editable", () => { expect(textReadError("short", MAX_TEXT_BYTES+1, true)).not.toBe(""); expect(textReadError("short", 5, false)).not.toBe(""); expect(textReadError("a\0b",3,true)).not.toBe(""); expect(textReadError("完整文本",12,true)).toBe(""); });
 it("continues after a failed item and preserves each actual outcome", async () => { const visited:string[]=[]; const results=await runFileBatch(["first","denied","last"], async item=>{visited.push(item); if(item==="denied")throw Error("permission denied");}); expect(visited).toEqual(["first","denied","last"]); expect(results.map(v=>v.success)).toEqual([true,false,true]); expect(results[1].error).toBe("permission denied"); });
});
