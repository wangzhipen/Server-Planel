import { describe, expect, it } from "vitest";

import { channelLabel, guessHost } from "./k8s-upgrade";

describe("K3s upgrade helpers", () => {
  it("names release lines", () => {
    expect(channelLabel("v1.36", "v1.36.5+k3s1")).toBe("当前小版本的最新补丁");
    expect(channelLabel("v1.37", "v1.36.5+k3s1")).toBe("下一个小版本");
  });
  it("matches a node to its host by address, then by name", () => {
    const hosts = [{ id: "a", name: "web02", address: "198.51.100.20" }, { id: "b", name: "worker-1", address: "10.0.0.9" }];
    expect(guessHost({ name: "x", internalIp: "10.0.0.9" }, hosts)?.id).toBe("b");
    expect(guessHost({ name: "WEB02", internalIp: "172.16.0.2" }, hosts)?.id).toBe("a");
    expect(guessHost({ name: "y", internalIp: "1.1.1.1" }, hosts)).toBeUndefined();
  });
});
