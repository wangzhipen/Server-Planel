import { describe, expect, it } from "vitest";
import { CATALOG, formValuesYAML } from "./k8s-helm";

describe("helm catalog forms", () => {
  it("writes nested values, quotes strings and keeps numbers", () => {
    const mysql = CATALOG.find((item) => item.id === "mysql")!;
    const yaml = formValuesYAML(mysql.fields, { "auth.rootPassword": "p:w#1", "primary.persistence.size": "20Gi", "auth.password": "" }, true);
    expect(yaml).toContain("global:\n  imageRegistry: \"docker.m.daocloud.io\"\n  security:\n    allowInsecureImages: true\n");
    expect(yaml).toContain("auth:\n  rootPassword: \"p:w#1\"\n  database: \"app\"\n  username: \"app\"\n");
    expect(yaml).not.toContain("password: \"\"");
    expect(yaml).toContain("primary:\n  persistence:\n    size: \"20Gi\"\n");
    const nginx = CATALOG.find((item) => item.id === "nginx")!;
    expect(formValuesYAML(nginx.fields, { replicaCount: "3" }, false)).toBe("replicaCount: 3\nservice:\n  type: \"ClusterIP\"\n");
  });
});

describe("catalog image sources", () => {
  it("pins every Bitnami chart and reads its images from bitnamilegacy", () => {
    for (const item of CATALOG) {
      expect(item.version).toMatch(/^\d+\.\d+\.\d+$/);
      expect(Object.values(item.fixed || {}).every((value) => value.startsWith("bitnamilegacy/"))).toBe(true);
    }
    const minio = CATALOG.find((item) => item.id === "minio")!;
    const yaml = formValuesYAML(minio.fields, {}, true, minio.fixed);
    expect(yaml).toContain("repository: \"bitnamilegacy/minio\"");
    expect(yaml).toContain("repository: \"bitnamilegacy/minio-object-browser\"");
    expect(yaml).toContain("allowInsecureImages: true");
  });
});
