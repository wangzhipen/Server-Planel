import { describe, expect, it } from "vitest";
import { ingressBackends, selects } from "./k8s-app-topology";
import { requested } from "./k8s-node-detail";

describe("app topology", () => {
  it("matches a Service selector against pod template labels", () => {
    expect(selects({ app: "web" }, { app: "web", tier: "front" })).toBe(true);
    expect(selects({ app: "web", tier: "api" }, { app: "web" })).toBe(false);
    expect(selects({}, { app: "web" })).toBe(false);
  });

  it("lists every Service an Ingress routes to", () => {
    const ingress = { spec: { defaultBackend: { service: { name: "fallback" } }, rules: [{ http: { paths: [{ backend: { service: { name: "web" } } }, { backend: { service: { name: "api" } } }] } }] } };
    expect(ingressBackends(ingress).sort()).toEqual(["api", "fallback", "web"]);
  });

  it("sums requests of pods that still hold resources", () => {
    const pod = (phase: string, cpu: string, memory: string) => ({ status: { phase }, spec: { containers: [{ resources: { requests: { cpu, memory } } }] } });
    expect(requested([pod("Running", "250m", "128Mi"), pod("Running", "1", "1Gi"), pod("Succeeded", "4", "4Gi")])).toEqual({ cpu: 1.25, memory: 1152 * 1024 * 1024 });
  });
});
