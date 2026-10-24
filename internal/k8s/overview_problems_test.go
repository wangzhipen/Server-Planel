package k8s

import "testing"

func TestPodProblemsExplainsUnavailablePods(t *testing.T) {
	pods := []map[string]any{
		{"metadata": map[string]any{"namespace": "kube-system", "name": "coredns-1", "ownerReferences": []any{map[string]any{"kind": "ReplicaSet", "name": "coredns-7"}}},
			"status": map[string]any{"phase": "Pending", "containerStatuses": []any{map[string]any{"name": "coredns", "ready": false, "state": map[string]any{"waiting": map[string]any{"reason": "ImagePullBackOff", "message": "Back-off pulling image"}}}}}},
		{"metadata": map[string]any{"namespace": "default", "name": "ok"}, "status": map[string]any{"phase": "Running", "containerStatuses": []any{map[string]any{"ready": true}}}},
		{"metadata": map[string]any{"namespace": "default", "name": "job-done"}, "status": map[string]any{"phase": "Succeeded"}},
		{"metadata": map[string]any{"namespace": "default", "name": "pending"}, "status": map[string]any{"phase": "Pending", "conditions": []any{map[string]any{"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": "0/1 nodes are available: 1 Insufficient memory."}}}},
	}
	events := []map[string]any{{"type": "Warning", "reason": "FailedScheduling", "message": "0/1 nodes are available: 1 Insufficient memory.", "involvedObject": map[string]any{"namespace": "default", "name": "pending"}}}
	problems := podProblems(pods, events)
	if len(problems) != 2 {
		t.Fatalf("problems = %+v", problems)
	}
	byPod := map[string]Problem{}
	for _, p := range problems {
		byPod[p.Pod] = p
	}
	coredns := byPod["coredns-1"]
	if coredns.Reason != "ImagePullBackOff" || coredns.Owner != "ReplicaSet/coredns-7" || len(coredns.Diagnoses) == 0 || coredns.Diagnoses[0].Code != "IMAGE_PULL" {
		t.Fatalf("coredns = %+v", coredns)
	}
	pending := byPod["pending"]
	if pending.Reason != "Unschedulable" || len(pending.Diagnoses) == 0 || pending.Diagnoses[0].Code != "INSUFFICIENT_MEMORY" {
		t.Fatalf("pending = %+v", pending)
	}
}
