import { describe, expect, it } from "vitest";
import { parseDatabaseEngines } from "./database-management-page";
describe("database service status", () => {
  it("does not call an unknown PostgreSQL service stopped just because psql exists", () => {
    const data = parseDatabaseEngines("service mysqld active\nservice postgresql unknown\nversion mysql mysqld 8.0.40\nversion postgresql psql (PostgreSQL) 9.2.24\n");
    expect(data.mysql.state).toBe("running"); expect(data.postgresql.state).toBe("unknown");
  });
  it("still distinguishes a confirmed inactive service from a missing installation", () => {
    expect(parseDatabaseEngines("service postgresql inactive\n").postgresql.state).toBe("stopped");
    expect(parseDatabaseEngines("service postgresql unknown\n").postgresql.state).toBe("missing");
  });
});

it("accepts versioned and custom process-backed database units", () => {
 expect(parseDatabaseEngines("service postgresql unknown\nservice postgresql-16 active\n").postgresql.state).toBe("running");
 expect(parseDatabaseEngines("service mysql unknown\nservice mysql active\n").mysql.state).toBe("running");
 expect(parseDatabaseEngines("service postgresql@16-main inactive\n").postgresql.state).toBe("stopped");
});

it("reads MongoDB like the other engines", () => {
  const data = parseDatabaseEngines("service mongod active\nversion mongodb db version v7.0.14\n");
  expect(data.mongodb).toEqual({ state: "running", version: "7.0.14" });
  expect(parseDatabaseEngines("service mongod unknown\n").mongodb.state).toBe("missing");
});
