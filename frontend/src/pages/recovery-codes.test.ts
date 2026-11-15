import { describe, expect, it } from "vitest";
import { readRecoveryNotice } from "@/components/recovery-notice";
import { recoveryCodesFile } from "@/pages/recovery-codes";

describe("recovery codes", () => {
  it("saves a set as a plain text file, one code per line", () => {
    const text = recoveryCodesFile(["abcde-23456", "fghjk-78923"], "Header", "Note");
    expect(text.split("\r\n")).toEqual(["Header", "", "abcde-23456", "fghjk-78923", "", "Note", ""]);
  });

  it("reads the count left after a recovery sign-in, and nothing else", () => {
    expect(readRecoveryNotice("a=1; sp_recovery_left=7; b=2")).toBe(7);
    expect(readRecoveryNotice("sp_recovery_left=0")).toBe(0);
    expect(readRecoveryNotice("")).toBeNull();
    expect(readRecoveryNotice("sp_recovery_left=")).toBeNull();
    expect(readRecoveryNotice("sp_recovery_left=<script>")).toBeNull();
    expect(readRecoveryNotice("sp_recovery_left=123")).toBeNull();
    expect(readRecoveryNotice("other_sp_recovery_left=3")).toBeNull();
  });
});
