import { describe, expect, it } from "vitest";

import { imageRegistry, withMirror, withoutTag } from "./k8s-images";

describe("image names", () => {
  it("finds the registry", () => {
    expect(imageRegistry("nginx:1.27")).toBe("");
    expect(imageRegistry("bitnami/redis")).toBe("");
    expect(imageRegistry("harbor.lan:5000/app/web:1")).toBe("harbor.lan:5000");
  });
  it("drops the tag but keeps a registry port", () => {
    expect(withoutTag("harbor.lan:5000/app/web:1")).toBe("harbor.lan:5000/app/web");
    expect(withoutTag("harbor.lan:5000/app/web")).toBe("harbor.lan:5000/app/web");
    expect(withoutTag("nginx@sha256:abc")).toBe("nginx");
  });
  it("completes Docker Hub images with a mirror", () => {
    expect(withMirror("nginx:1.27", "docker.m.daocloud.io")).toBe("docker.m.daocloud.io/library/nginx:1.27");
    expect(withMirror("bitnami/redis", "docker.m.daocloud.io")).toBe("docker.m.daocloud.io/bitnami/redis");
  });
});
