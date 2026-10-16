import { describe, expect, it } from "vitest";
import { parseComposeList } from "./compose-existing";
import { checkCustomSpec, splitCommand } from "./docker-custom-create";

const tx = (zh: string) => zh;

describe("existing compose projects", () => {
  it("parses docker compose ls", () => {
    expect(parseComposeList('[{"Name":"blog","Status":"running(2)","ConfigFiles":"/srv/blog/compose.yml"}]')).toEqual([{ name: "blog", status: "running(2)", files: ["/srv/blog/compose.yml"] }]);
    expect(parseComposeList("not json")).toEqual([]);
  });
});

describe("custom container form", () => {
  const base = { containerName: "web", imageRef: "nginx:1.27", ports: ["8080:80"], env: ["TZ=Asia/Shanghai"], binds: ["/srv/www:/usr/share/nginx/html:ro"], restartPolicy: "unless-stopped", memoryMiB: 0, cpuMilli: 0, command: [] };
  it("accepts an ordinary container", () => {
    expect(checkCustomSpec(base, tx)).toBe("");
  });
  it("rejects system mounts and bad ports", () => {
    expect(checkCustomSpec({ ...base, binds: ["/etc:/x"] }, tx)).toContain("系统目录");
    expect(checkCustomSpec({ ...base, ports: ["80"] }, tx)).toContain("端口");
  });
  it("splits commands with quotes", () => {
    expect(splitCommand(`sh -c "echo hi there"`)).toEqual(["sh", "-c", "echo hi there"]);
  });
});
