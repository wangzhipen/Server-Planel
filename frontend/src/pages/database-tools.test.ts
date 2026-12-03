import { describe, expect, it } from "vitest";
import { alterTableSql, columnSql, createTableSql, csvStatements, draftFromColumn, parseCsv } from "./database-tools";

describe("database tools", () => {
  it("reads CSV with quotes, separators and line endings", () => {
    expect(parseCsv('﻿id,name\r\n1,"a, ""b"""\n2,"x\ny"\n')).toEqual([["id", "name"], ["1", 'a, "b"'], ["2", "x\ny"]]);
    expect(parseCsv("a;b\n1;2")).toEqual([["a", "b"], ["1", "2"]]);
    expect(parseCsv("a\tb\n1\t")).toEqual([["a", "b"], ["1", ""]]);
  });

  it("batches inserts and escapes values", () => {
    const rows = Array.from({ length: 2500 }, (_, index) => [String(index), index === 1 ? "it's \\" : null]);
    const statements = csvStatements("t`x", ["id", "name"], rows, "ignore");
    expect(statements.length).toBe(3);
    expect(statements[0].sql.startsWith("INSERT IGNORE INTO `t``x` (`id`, `name`) VALUES ('0', NULL), ('1', 'it''s \\\\')")).toBe(true);
    expect(statements.map((item) => [item.from, item.to])).toEqual([[0, 999], [1000, 1999], [2000, 2499]]);
    expect(statements.every((item) => item.sql.length <= 61_000)).toBe(true);
  });

  it("writes table definitions", () => {
    expect(columnSql({ name: "price", type: "DECIMAL", length: "10,2", nullable: false, defaultValue: "0", autoIncrement: false, primary: false })).toBe("`price` DECIMAL(10,2) NOT NULL DEFAULT 0");
    expect(columnSql({ name: "s", type: "ENUM", length: "a,b'c", nullable: true, defaultValue: "a", autoIncrement: false, primary: false })).toBe("`s` ENUM('a','b''c') NULL DEFAULT 'a'");
    expect(columnSql({ name: "at", type: "DATETIME", length: "", nullable: true, defaultValue: "current_timestamp", autoIncrement: false, primary: false })).toBe("`at` DATETIME NULL DEFAULT CURRENT_TIMESTAMP");
    const sql = createTableSql("posts", [{ name: "id", type: "BIGINT", length: "", nullable: true, defaultValue: "", autoIncrement: true, primary: true }], "博客");
    expect(sql).toContain("`id` BIGINT NOT NULL AUTO_INCREMENT,\n  PRIMARY KEY (`id`)");
    expect(sql).toContain("COMMENT='博客'");
  });

  it("writes table changes", () => {
    const draft = draftFromColumn({ name: "title", type: "varchar(120)", nullable: false });
    expect(draft).toMatchObject({ type: "VARCHAR", length: "120", nullable: false });
    const base = { column: "title", draft: { ...draft, name: "headline" }, after: "id", indexName: "idx", indexColumns: "a, b", unique: true, newName: "articles" };
    expect(alterTableSql("posts", "change", base)).toBe("ALTER TABLE `posts` CHANGE COLUMN `title` `headline` VARCHAR(120) NOT NULL AFTER `id`");
    expect(alterTableSql("posts", "addIndex", base)).toBe("ALTER TABLE `posts` ADD UNIQUE INDEX `idx` (`a`, `b`)");
    expect(alterTableSql("posts", "rename", base)).toBe("RENAME TABLE `posts` TO `articles`");
  });
});
