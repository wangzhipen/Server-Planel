package k8s

import "testing"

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
