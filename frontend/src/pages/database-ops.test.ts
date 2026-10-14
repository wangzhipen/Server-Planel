import { describe, expect, it } from "vitest";
import { databaseAdvice, fragmented, overviewMap, parseTables } from "./database-ops";

const tx = (zh: string, _en: string, values?: Record<string, unknown>) => zh.replace(/\{(\w+)\}/g, (_, key) => String(values?.[key] ?? ""));

describe("database operations advice", () => {
  it("flags a cold buffer pool, connection pressure, disk temp tables and fragmentation", () => {
    const values = overviewMap([
      ["Uptime", "86400"], ["Innodb_buffer_pool_read_requests", "100000"], ["Innodb_buffer_pool_reads", "5000"],
      ["max_connections", "100"], ["Max_used_connections", "95"], ["Created_tmp_tables", "4000"], ["Created_tmp_disk_tables", "2000"],
      ["slow_query_log", "OFF"], ["innodb_buffer_pool_size", "134217728"],
    ]);
    const tables = parseTables([["shop", "orders", "InnoDB", "1000", "50000000", "1000000", "40000000", "utf8mb4_general_ci"], ["shop", "logs", "MyISAM", "10", "1024", "0", "0", ""]]);
    expect(fragmented(tables[0])).toBe(true);
    expect(fragmented(tables[1])).toBe(false);
    const titles = databaseAdvice(values, tables, tx as never).map((item) => `${item.level}:${item.title}`);
    expect(titles).toEqual(expect.arrayContaining([
      "warn:缓冲池命中率 95.00%", "warn:连接数峰值 95/100", "warn:磁盘临时表占 50%", "info:慢查询日志未开启", "warn:1 张表碎片较多", "info:1 张 MyISAM 表",
    ]));
  });

  it("stays quiet on a healthy, fresh server", () => {
    const values = overviewMap([["Uptime", "60"], ["max_connections", "151"], ["Max_used_connections", "3"], ["slow_query_log", "ON"]]);
    expect(databaseAdvice(values, [], tx as never).filter((item) => item.level === "warn")).toEqual([]);
  });
});
