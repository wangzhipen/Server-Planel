package taskcenter

import (
	"encoding/json"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"strings"
	"testing"
)

func TestDockerTaskJSONDoesNotExposeDurableExecutionInputs(t *testing.T) {
	secret := "private-environment-sentinel"
	raw := EncodeDockerSourceWithMode("host-1", "ssh", protocol.DockerRequest{Action: "project_save", ProjectName: "my-project", ComposeContent: "POSTGRES_PASSWORD: " + secret, ProjectFiles: map[string]string{"init.sql": "private-sql-sentinel"}})
	task := Task{ID: "task-1", Source: SourceDocker, SourceID: raw, HostID: "host-1", Status: Queued}
	for _, response := range []any{task, []Task{task}, map[string]any{"task": task, "success": true}} {
		encoded, err := json.Marshal(response)
		if err != nil || strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "private-sql-sentinel") || strings.Contains(string(encoded), "composeContent") || strings.Contains(string(encoded), "projectFiles") {
			t.Fatal("public task serialization exposed private inputs")
		}
		if !strings.Contains(string(encoded), "my-project") {
			t.Fatal("public project association lost")
		}
	}
	source, err := DecodeDockerSource(task.SourceID)
	if err != nil || source.Request.ComposeContent != "POSTGRES_PASSWORD: "+secret {
		t.Fatal("public serialization changed durable retry request")
	}
}
