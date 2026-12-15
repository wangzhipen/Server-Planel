import { beforeAll, describe, expect, it } from "vitest";
import { errorMessage } from "@/errors";
import { createTranslator, loadLanguage } from "@/i18n";

beforeAll(() => loadLanguage("en-US"));

// A server error written in both languages showed both at once (the licence
// signature error, found in acceptance, r533).
describe("bilingual server errors", () => {
  const error = Object.assign(new Error("授权文件的签名不对，可能被改过或不是本面板签发的 / The licence signature does not match: it was changed or was not issued for this panel"), { code: "INVALID_ARGUMENT" });

  it("shows only the reader's language", () => {
    expect(errorMessage(error, createTranslator("zh-CN"))).toBe("授权文件的签名不对，可能被改过或不是本面板签发的");
    expect(errorMessage(error, createTranslator("en-US"))).toBe("The licence signature does not match: it was changed or was not issued for this panel");
  });

  it("leaves other messages with a slash alone", () => {
    const plain = Object.assign(new Error("无法读取 /etc/hosts"), { code: "OPERATION_FAILED" });
    expect(errorMessage(plain, createTranslator("zh-CN"))).toContain("/etc/hosts");
  });
});
