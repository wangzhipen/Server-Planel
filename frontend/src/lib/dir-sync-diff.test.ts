import { describe, expect, it } from "vitest";
import { computeDirSyncDiff, summarizeDirSyncDiff } from "@/lib/dir-sync-diff";

describe("computeDirSyncDiff", () => {
  it("classifies add, update, remoteOnly, and same with mtime tolerance", () => {
    const local = [
      { rel: "index.html", name: "index.html", path: "site/index.html", size: 120, modified: 1700000000 },
      { rel: "app.js", name: "app.js", path: "site/app.js", size: 500, modified: 1700000050 },
      { rel: "new.css", name: "new.css", path: "site/new.css", size: 80, modified: 1700000100 },
    ];
    const remote = [
      { rel: "index.html", name: "index.html", path: "/var/www/index.html", size: 120, modified: 1700000001 },
      { rel: "app.js", name: "app.js", path: "/var/www/app.js", size: 420, modified: 1700000050 },
      { rel: "old.txt", name: "old.txt", path: "/var/www/old.txt", size: 30, modified: 1699999000 },
    ];

    const diff = computeDirSyncDiff(local, remote);
    expect(diff.map((d) => [d.rel, d.status])).toEqual([
      ["new.css", "add"],
      ["app.js", "update"],
      ["old.txt", "remoteOnly"],
      ["index.html", "same"],
    ]);

    const summary = summarizeDirSyncDiff(diff);
    expect(summary).toEqual({ add: 1, update: 1, remoteOnly: 1, same: 1, total: 4 });
  });
});
