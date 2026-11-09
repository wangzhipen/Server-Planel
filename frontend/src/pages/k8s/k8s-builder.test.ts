import { describe, expect, it } from "vitest";

import { buildObjects, copyForm, currentUtilization, emptyForm, emptyVolume, formFromObjects, utilizationTarget, validate, withUtilizationTargets } from "./k8s-builder";

describe("k8s builder", () => {
  const base = () => {
    const form = emptyForm("dev");
    form.name = "web";
    form.containers[0].image = "nginx:1.27";
    form.containers[0].ports = [80];
    return form;
  };

  it("builds command checks, imported env and the CronJob overlap policy, and reads them back", () => {
    const form = base();
    form.kind = "CronJob";
    form.concurrency = "Replace";
    form.containers[0].probe = { type: "exec", path: "/", port: 80, command: "pg_isready -U postgres", delay: 40, period: 20, failures: 5 };
    form.containers[0].envFrom = [{ kind: "secret", name: "db" }, { kind: "configMap", name: "settings" }];
    const [job] = buildObjects(form);
    expect(job.spec.concurrencyPolicy).toBe("Replace");
    const container = job.spec.jobTemplate.spec.template.spec.containers[0];
    expect(container.livenessProbe).toMatchObject({ exec: { command: ["pg_isready", "-U", "postgres"] }, initialDelaySeconds: 40, periodSeconds: 20, failureThreshold: 5 });
    expect(container.envFrom).toEqual([{ secretRef: { name: "db" } }, { configMapRef: { name: "settings" } }]);
    const back = formFromObjects([job])!;
    expect(back.concurrency).toBe("Replace");
    expect(back.containers[0].probe).toMatchObject({ type: "exec", command: "pg_isready -U postgres", delay: 40, failures: 5 });
    expect(back.containers[0].envFrom).toEqual([{ kind: "secret", name: "db" }, { kind: "configMap", name: "settings" }]);
  });

  it("builds a deployment with a claim, a service and an ingress", () => {
    const form = base();
    form.replicas = 2;
    form.volumes = [{ ...emptyVolume(0), mountPath: "/usr/share/nginx/html", size: "2Gi" }];
    form.access = { type: "Ingress", port: 80, nodePort: 0, host: "web.example.com", path: "/", ingressClass: "traefik" };
    const objects = buildObjects(form);
    expect(objects.map((object) => object.kind)).toEqual(["PersistentVolumeClaim", "Deployment", "Service", "Ingress"]);
    const deployment = objects[1];
    expect(deployment.spec.replicas).toBe(2);
    expect(deployment.spec.strategy.type).toBe("Recreate");
    expect(deployment.spec.selector.matchLabels).toEqual({ app: "web" });
    expect(deployment.spec.template.spec.volumes[0].persistentVolumeClaim.claimName).toBe("web-data-0");
    expect(objects[3].spec.rules[0].host).toBe("web.example.com");
    expect(validate(form)).toEqual([]);
  });

  it("gives a statefulset claim templates and a headless service", () => {
    const form = base();
    form.kind = "StatefulSet";
    form.volumes = [emptyVolume(0)];
    const objects = buildObjects(form);
    expect(objects.map((object) => object.kind)).toEqual(["StatefulSet", "Service"]);
    expect(objects[0].spec.volumeClaimTemplates[0].metadata.name).toBe("data-0");
    expect(objects[0].spec.serviceName).toBe("web-headless");
    expect(objects[1].spec.clusterIP).toBe("None");
  });

  it("round-trips a form through objects", () => {
    const form = base();
    form.containers[0].env = [{ name: "MODE", value: "prod" }, { name: "DB_PASSWORD", value: "", secret: { name: "db", key: "password" } }];
    form.containers[0].memoryLimit = "512Mi";
    form.containers[0].probe = { type: "http", path: "/healthz", port: 80 };
    form.access = { type: "NodePort", port: 80, nodePort: 30080, host: "", path: "/", ingressClass: "" };
    const again = formFromObjects(buildObjects(form))!;
    expect(again.name).toBe("web");
    expect(again.containers[0].env).toEqual(form.containers[0].env);
    expect(again.containers[0].memoryLimit).toBe("512Mi");
    expect(again.containers[0].probe).toMatchObject({ type: "http", path: "/healthz", port: 80 });
    expect(again.access.type).toBe("NodePort");
    expect(again.access.nodePort).toBe(30080);
    expect(buildObjects(again)).toEqual(buildObjects({ ...form, base: again.base }));
  });

  it("keeps fields the form does not manage", () => {
    const existing = { apiVersion: "apps/v1", kind: "Deployment", metadata: { name: "api", namespace: "dev", uid: "x", resourceVersion: "9" }, spec: { replicas: 1, selector: { matchLabels: { app: "api" } }, template: { metadata: { labels: { app: "api" } }, spec: { nodeSelector: { disk: "ssd" }, containers: [{ name: "api", image: "api:1", securityContext: { runAsNonRoot: true } }] } } }, status: { readyReplicas: 1 } };
    const form = formFromObjects([existing])!;
    form.containers[0].image = "api:2";
    const [deployment] = buildObjects(form);
    expect(deployment.spec.template.spec.nodeSelector).toEqual({ disk: "ssd" });
    expect(deployment.spec.template.spec.containers[0].securityContext).toEqual({ runAsNonRoot: true });
    expect(deployment.spec.template.spec.containers[0].image).toBe("api:2");
    expect(deployment.status).toBeUndefined();
    expect(deployment.metadata.uid).toBeUndefined();
  });

  it("copies a workload with its own claims", () => {
    const existing = { apiVersion: "apps/v1", kind: "Deployment", metadata: { name: "api", namespace: "dev" }, spec: { selector: { matchLabels: { app: "api" } }, template: { metadata: { labels: { app: "api" } }, spec: { containers: [{ name: "api", image: "api:1", volumeMounts: [{ name: "d", mountPath: "/d" }] }], volumes: [{ name: "d", persistentVolumeClaim: { claimName: "api-d" } }] } } } };
    const form = copyForm(existing, "api-2")!;
    const objects = buildObjects(form);
    expect(objects[0].kind).toBe("PersistentVolumeClaim");
    expect(objects[0].metadata.name).toBe("api-2-d");
    expect(objects[1].spec.selector.matchLabels).toEqual({ app: "api-2" });
  });

  it("rejects invalid input", () => {
    const form = base();
    form.name = "Web_1";
    form.containers[0].image = "";
    form.containers[0].cpuLimit = "lots";
    expect(validate(form)).toEqual(expect.arrayContaining(["name", "containers.0.image", "containers.0.resources"]));
  });

  it("builds scheduling and an autoscaler, and reads them back", () => {
    const form = base();
    form.containers[0].cpuRequest = "500m";
    form.nodeSelector = [{ key: "kubernetes.io/hostname", value: "node-2" }, { key: "disktype", value: "ssd" }];
    form.tolerations = [{ key: "dedicated", value: "", effect: "NoSchedule" }];
    form.autoscale = { enabled: true, min: 2, max: 5, cpu: 70 };
    const objects = buildObjects(form);
    const workload = objects.find((object) => object.kind === "Deployment")!;
    expect(workload.spec.replicas).toBe(2);
    expect(workload.spec.template.spec.nodeSelector).toEqual({ "kubernetes.io/hostname": "node-2", disktype: "ssd" });
    expect(workload.spec.template.spec.tolerations).toEqual([{ key: "dedicated", operator: "Exists", effect: "NoSchedule" }]);
    const hpa = objects.find((object) => object.kind === "HorizontalPodAutoscaler")!;
    expect(hpa.spec).toMatchObject({ minReplicas: 2, maxReplicas: 5, scaleTargetRef: { kind: "Deployment", name: "web" } });
    const back = formFromObjects(objects)!;
    expect(back.nodeSelector).toEqual(form.nodeSelector);
    expect(back.tolerations).toEqual(form.tolerations);
    expect(back.autoscale).toMatchObject(form.autoscale);
    expect(validate(back)).toEqual([]);
  });

  it("keeps the current replica count when an existing workload gets an autoscaler", () => {
    const form = base();
    form.base = { apiVersion: "apps/v1", kind: "Deployment", metadata: { name: "web", namespace: "dev" }, spec: { replicas: 4 } };
    form.autoscale = { enabled: true, min: 1, max: 6, cpu: 80 };
    expect(buildObjects(form).find((object) => object.kind === "Deployment")!.spec.replicas).toBe(4);
    form.autoscale.max = 0;
    expect(validate(form)).toContain("autoscale");
  });
});

describe("autoscaler targets", () => {
  const autoscaler = {
    spec: { metrics: [
      { type: "Resource", resource: { name: "cpu", target: { type: "Utilization", averageUtilization: 70 } } },
      { type: "Pods", pods: { metric: { name: "requests" }, target: { type: "AverageValue", averageValue: "10" } } },
    ] },
    status: { currentMetrics: [{ type: "Resource", resource: { name: "cpu", current: { averageUtilization: 42 } } }] },
  };
  it("reads targets and current use", () => {
    expect(utilizationTarget(autoscaler, "cpu")).toBe(70);
    expect(utilizationTarget(autoscaler, "memory")).toBeUndefined();
    expect(currentUtilization(autoscaler, "cpu")).toBe(42);
  });
  it("sets cpu and memory and keeps other metrics", () => {
    const metrics = withUtilizationTargets(autoscaler.spec.metrics, 60, 80);
    expect(metrics.map((item) => item.resource?.name || item.type)).toEqual(["cpu", "memory", "Pods"]);
    expect(metrics[0].resource.target.averageUtilization).toBe(60);
    expect(withUtilizationTargets(metrics, 0, 75).map((item) => item.resource?.name || item.type)).toEqual(["memory", "Pods"]);
  });
});

describe("editing a workload with an autoscaler", () => {
  it("keeps a memory target the form does not show", () => {
    const form = emptyForm();
    form.name = "web"; form.namespace = "default"; form.containers[0].image = "nginx";
    form.autoscale = { enabled: true, min: 1, max: 4, cpu: 70 };
    const objects = buildObjects(form);
    const hpa = objects.find((object) => object.kind === "HorizontalPodAutoscaler")!;
    hpa.spec.metrics = withUtilizationTargets(hpa.spec.metrics, 70, 85);
    const back = formFromObjects(objects)!;
    back.autoscale.cpu = 50;
    const rebuilt = buildObjects(back).find((object) => object.kind === "HorizontalPodAutoscaler")!;
    expect(utilizationTarget(rebuilt, "cpu")).toBe(50);
    expect(utilizationTarget(rebuilt, "memory")).toBe(85);
  });
});
