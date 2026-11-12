import { describe, expect, it } from "vitest";
import { candidates, nameFromDir } from "./managed-apps";

const project = {
  dir: "/opt/Shop_API",
  exists: true,
  jars: ["target/shop-1.0.jar"],
  node: null,
  python: ["main.py", "app.py"],
  binaries: [],
  venv: true,
  runtimes: { java: "openjdk 17" },
  suggested: "java" as const,
};

describe("managed app wizard", () => {
  it("suggests entries for the chosen kind and none for a command", () => {
    expect(candidates(project, "java")).toEqual(["target/shop-1.0.jar"]);
    expect(candidates(project, "python")).toEqual(["main.py", "app.py"]);
    expect(candidates(project, "node")).toEqual([]);
    expect(candidates(project, "command")).toEqual([]);
    expect(candidates(undefined, "java")).toEqual([]);
  });

  it("names the service after the folder in the characters systemd units allow", () => {
    expect(nameFromDir("/opt/Shop_API/")).toBe("shop-api");
    expect(nameFromDir("/srv/my.app v2")).toBe("my-app-v2");
    expect(nameFromDir("/")).toBe("");
    expect(nameFromDir("/opt/" + "x".repeat(60))).toHaveLength(40);
  });
});
