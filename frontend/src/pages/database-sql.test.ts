import { describe, expect, it } from "vitest";
import { isReadStatement, resultCsv, sqlKind } from "@/pages/database-sql";

describe("SQL editor helpers", () => {
  it("finds the first keyword past comments", () => {
    expect(sqlKind("-- note\n/* x */ (SELECT 1)", "mysql")).toBe("select");
    expect(sqlKind("# c\nshow tables", "mysql")).toBe("show");
    expect(isReadStatement("update t set a = 1", "postgresql")).toBe(false);
    expect(isReadStatement("WITH a AS (SELECT 1) SELECT * FROM a", "postgresql")).toBe(true);
  });
  it("writes CSV with quotes and empty NULLs", () => {
    expect(resultCsv({ columns: [{ name: "a" }, { name: "b" }], records: [["x,y", null], ['say "hi"', "1"]] })).toBe('a,b\r\n"x,y",\r\n"say ""hi""",1');
  });
});
