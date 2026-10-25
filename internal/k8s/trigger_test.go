package k8s

import (
	"context"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestTriggerCreatesOwnedJobFromTemplate(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/apis/batch/v1/namespaces/shop/cronjobs/report"] = map[string]any{
		"apiVersion": "batch/v1", "kind": "CronJob", "metadata": map[string]any{"name": "report", "namespace": "shop", "uid": "u-1"},
		"spec": map[string]any{"schedule": "0 3 * * *", "jobTemplate": map[string]any{
			"metadata": map[string]any{"labels": map[string]any{"app": "report"}},
			"spec":     map[string]any{"template": map[string]any{"spec": map[string]any{"restartPolicy": "Never", "containers": []any{map[string]any{"name": "run", "image": "busybox"}}}}},
		}},
	}
	name, err := service.Trigger(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", "shop", "report")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "report-manual-") {
		t.Fatalf("job name = %q", name)
	}
	job := api.memory.objects["/apis/batch/v1/namespaces/shop/jobs/"+name]
	if job == nil {
		t.Fatalf("job not created; objects = %v", keys(api.memory.objects))
	}
	if dig(job, "metadata", "ownerReferences") == nil {
		t.Fatal("job is not owned by the CronJob")
	}
	if str(job, "metadata", "labels", "app") != "report" {
		t.Fatalf("labels not copied: %v", dig(job, "metadata"))
	}
}

func keys(objects map[string]map[string]any) []string {
	out := []string{}
	for key := range objects {
		out = append(out, key)
	}
	return out
}
