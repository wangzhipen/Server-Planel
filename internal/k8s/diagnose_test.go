package k8s

import (
	"testing"
	"time"
)

func TestDiagnose(t *testing.T) {
	pod := decode(t, `{"kind":"Pod","metadata":{"name":"web-1"},"status":{"phase":"Running","containerStatuses":[
		{"name":"app","state":{"waiting":{"reason":"CrashLoopBackOff"}},"lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}},
		{"name":"side","state":{"waiting":{"reason":"ImagePullBackOff","message":"Back-off pulling image \"x\": dial tcp 1.2.3.4:443: i/o timeout"}}}]}}`)
	events := []map[string]any{
		decode(t, `{"type":"Warning","reason":"FailedScheduling","message":"0/1 nodes are available: 1 Insufficient memory.","involvedObject":{"name":"web-2"}}`),
		decode(t, `{"type":"Warning","reason":"FailedAttachVolume","message":"Multi-Attach error for volume \"pvc-1\" Volume is already used by pod(s) web-0","involvedObject":{"name":"web-3"}}`),
		decode(t, `{"type":"Warning","reason":"FailedCreate","message":"pods \"web-x\" is forbidden: exceeded quota: dev, requested: memory=1Gi, used: memory=3Gi, limited: memory=4Gi","involvedObject":{"name":"web-rs"}}`),
		decode(t, `{"type":"Normal","reason":"Pulled","message":"ok","involvedObject":{"name":"web-1"}}`),
	}
	got := map[string]Diagnosis{}
	for _, d := range Diagnose(pod, nil, events) {
		got[d.Code] = d
	}
	for _, code := range []string{"OOM_KILLED", "IMAGE_PULL", "INSUFFICIENT_MEMORY", "MULTI_ATTACH", "QUOTA"} {
		if _, ok := got[code]; !ok {
			t.Errorf("missing %s in %v", code, got)
		}
	}
	if got["IMAGE_PULL"].Zh != "节点连不上镜像仓库（国内网络常见）" {
		t.Errorf("image diagnosis: %+v", got["IMAGE_PULL"])
	}
	if got["QUOTA"].Zh != "项目配额 dev 不够：本次需要 memory=1Gi，已用 memory=3Gi，上限 memory=4Gi" {
		t.Errorf("quota: %s", got["QUOTA"].Zh)
	}
}

func TestDiagnoseClockSkewOnSandbox(t *testing.T) {
	message := `Failed to create pod sandbox: failed to get sandbox image "registry.cn-hangzhou.aliyuncs.com/rancher/mirrored-pause:3.10.2": failed to pull image: tls: failed to verify certificate: x509: certificate has expired or is not yet valid: current time 2026-07-16T00:09:23+08:00 is before 2026-08-06T11:45:01Z`
	var got []Diagnosis
	diagnoseEvent("coredns-1", "FailedCreatePodSandBox", message, func(d Diagnosis) { got = append(got, d) })
	if len(got) != 1 || got[0].Code != "CLOCK_SKEW" {
		t.Fatalf("got %+v", got)
	}
	if d, ok := clockDiagnosis("x", "current time 2026-10-25T08:00:00Z is before 2026-10-25T08:05:00Z", time.Date(2026, 10, 25, 8, 1, 0, 0, time.UTC)); ok {
		t.Fatalf("a small skew is not a clock problem: %+v", d)
	}
	got = nil
	diagnoseEvent("p", "FailedCreatePodSandBox", "failed to setup network for sandbox: plugin type=flannel failed", func(d Diagnosis) { got = append(got, d) })
	if len(got) != 1 || got[0].Code != "SANDBOX_FAILED" {
		t.Fatalf("got %+v", got)
	}
}

func TestClockSkewHidesGenericPullFailure(t *testing.T) {
	events := []map[string]any{
		{"type": "Warning", "reason": "FailedCreatePodSandBox", "involvedObject": map[string]any{"name": "p"}, "message": "failed to pull image: x509: certificate has expired or is not yet valid: current time 2026-07-16T00:09:23+08:00 is before 2026-08-06T11:45:01Z"},
		{"type": "Warning", "reason": "FailedCreatePodSandBox", "involvedObject": map[string]any{"name": "p"}, "message": "failed to pull image: dial tcp: i/o timeout"},
	}
	got := Diagnose(map[string]any{}, nil, events)
	if len(got) != 1 || got[0].Code != "CLOCK_SKEW" {
		t.Fatalf("got %+v", got)
	}
}
