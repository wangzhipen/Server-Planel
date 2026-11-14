import { describe, expect, it } from "vitest";
import { clusterProblem } from "./cluster-problem";

const t = (key: string) => key;

describe("clusterProblem", () => {
  it("names the known connection failures", () => {
    expect(clusterProblem('kubernetes cluster is unavailable: Get "https://127.0.0.1:6443/version": agent session access denied', t)).toBe("k8sProblems.denied");
    expect(clusterProblem('kubernetes cluster is unavailable: Get "https://127.0.0.1:6443/version": agent is offline', t)).toBe("k8sProblems.offline");
    expect(clusterProblem('Get "https://127.0.0.1:6443/version": agent could not open the target connection', t)).toBe("k8sProblems.target");
    expect(clusterProblem("dial tcp 10.0.0.5:6443: connect: connection refused", t)).toBe("k8sProblems.refused");
    expect(clusterProblem("x509: certificate signed by unknown authority", t)).toBe("k8sProblems.certificate");
  });
  it("leaves other messages to be shown as they are", () => {
    expect(clusterProblem("集群名称已存在", t)).toBeNull();
    expect(clusterProblem("", t)).toBeNull();
  });
});
