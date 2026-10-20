import { describe, expect, it } from "vitest";

import { age, bytes, columnsFor, cores, formatBytes, formatCores, podStatus, replicas, workloadStatus } from "./k8s-format";

describe("k8s format", () => {
  it("prints ages like kubectl", () => {
    const now = Date.parse("2026-10-20T12:00:00Z");
    expect(age("2026-10-20T11:59:30Z", now)).toBe("30s");
    expect(age("2026-10-20T11:00:00Z", now)).toBe("60m");
    expect(age("2026-10-19T12:00:00Z", now)).toBe("24h");
    expect(age("2026-10-10T12:00:00Z", now)).toBe("10d");
  });

  it("parses quantities", () => {
    expect(bytes("512Mi")).toBe(512 * 1024 * 1024);
    expect(bytes("2G")).toBe(2e9);
    expect(cores("250m")).toBe(0.25);
    expect(cores("1500000000n")).toBe(1.5);
    expect(formatBytes(1536 * 1024 * 1024)).toBe("1.5 GB");
    expect(formatCores(0.25)).toBe("250m");
  });

  it("reports pod status with waiting reasons first", () => {
    expect(podStatus({ status: { phase: "Running", containerStatuses: [{ ready: false, state: { waiting: { reason: "CrashLoopBackOff" } } }] } }).text).toBe("CrashLoopBackOff");
    expect(podStatus({ status: { phase: "Running", containerStatuses: [{ ready: true, state: { running: {} } }] } }).tone).toBe("success");
    expect(podStatus({ metadata: { deletionTimestamp: "x" }, status: { phase: "Running" } }).text).toBe("Terminating");
  });

  it("computes workload readiness", () => {
    expect(replicas({ kind: "DaemonSet", status: { numberReady: 2, desiredNumberScheduled: 3 } })).toEqual({ ready: 2, desired: 3 });
    expect(workloadStatus({ kind: "Deployment", spec: { replicas: 3 }, status: { readyReplicas: 3 } }).tone).toBe("success");
    expect(workloadStatus({ kind: "Deployment", spec: { replicas: 0 }, status: {} }).tone).toBe("secondary");
    expect(workloadStatus({ kind: "Deployment", spec: { replicas: 2 }, status: { readyReplicas: 1 } }).tone).toBe("warning");
  });

  it("gives every kind a name and age column", () => {
    const columns = columnsFor({ name: "pods", kind: "Pod", group: "", version: "v1", namespaced: true, category: "workloads", zh: "", en: "" });
    expect(columns[0].key).toBe("name");
    expect(columns.at(-1)?.key).toBe("age");
    expect(columns.some((column) => column.key === "namespace")).toBe(true);
  });
});
