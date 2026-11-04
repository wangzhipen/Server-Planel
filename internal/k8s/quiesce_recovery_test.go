package k8s

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestQuiesceJournalSurvivesPartialFailureAndRestart(t *testing.T) {
	service, _, cluster := newTestService(t)
	replicas := map[string]int{"a": 3, "b": 2}
	patches := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /apis/apps/v1/namespaces/demo/deployments":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"metadata": map[string]any{"name": "a"}, "spec": map[string]any{"replicas": 3}}, map[string]any{"metadata": map[string]any{"name": "b"}, "spec": map[string]any{"replicas": 2}}}})
		case "GET /apis/apps/v1/namespaces/demo/statefulsets":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "PATCH /apis/apps/v1/namespaces/demo/deployments/a/scale", "PATCH /apis/apps/v1/namespaces/demo/deployments/b/scale":
			patches++
			var body struct {
				Spec struct {
					Replicas int `json:"replicas"`
				} `json:"spec"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			name := "a"
			if r.URL.Path == "/apis/apps/v1/namespaces/demo/deployments/b/scale" {
				name = "b"
			}
			if name == "b" && body.Spec.Replicas == 0 {
				http.Error(w, `{"reason":"InternalError"}`, 500)
				return
			}
			replicas[name] = body.Spec.Replicas
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, `{}`, 500)
		}
	}))
	defer server.Close()
	client, err := NewClient(Endpoint{Server: server.URL, CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	task := Task{ID: "journal-test", ClusterID: cluster.ID, State: "running", Data: map[string]string{}, UpdatedAt: time.Now()}
	tc := &taskContext{task: &task, client: client, service: service}
	runner := &backupRun{}
	if err := runner.quiesce(context.Background(), tc, "demo"); err == nil {
		t.Fatal("expected second scale failure")
	}
	if replicas["a"] != 0 || replicas["b"] != 2 {
		t.Fatal(replicas)
	}
	saved, err := service.Store.tasks(context.Background(), cluster.ID, "running")
	if err != nil || len(saved) != 1 {
		t.Fatalf("durable tasks=%+v %v", saved, err)
	}
	restoredTask := saved[0]
	restarted := &taskContext{task: &restoredTask, client: client, service: service}
	// Even when the backup metadata row is unavailable, rollback first uses
	// the journal's namespace and must report the metadata error honestly.
	if err := runner.rollback(context.Background(), restarted); err == nil {
		t.Fatal("missing metadata was reported as a successful rollback")
	}
	if replicas["a"] != 3 || replicas["b"] != 2 || restoredTask.Data["quiesced"] != "" {
		t.Fatalf("replicas=%v journal=%s", replicas, restoredTask.Data["quiesced"])
	}
	// A worker without durable storage refuses before changing a workload.
	task.Data = map[string]string{}
	tc.service = nil
	before := patches
	if err := runner.quiesce(context.Background(), tc, "demo"); err == nil {
		t.Fatal("journal unavailable was accepted")
	}
	if patches != before {
		t.Fatal("scaled before durable journal")
	}
	if err := runner.resume(context.Background(), tc, "demo"); err != nil {
		t.Fatal(err)
	}
	if patches != before {
		t.Fatal("rollback touched workloads after journal admission failed")
	}
}
