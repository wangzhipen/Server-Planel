package docker

import (
	"reflect"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// A container list read earlier showed a frozen "Up 3 hours"; the list now
// carries when each container started and stopped (r391 optimisation 9).
func TestContainerTimesComeFromInspect(t *testing.T) {
	containers := []protocol.DockerContainer{{ContainerID: "abc123"}, {ContainerID: "def456"}, {ContainerID: "bad id;rm"}}
	if got := ContainerTimesArgs(containers); !reflect.DeepEqual(got, []string{"inspect", "--format", ContainerTimesFormat, "abc123", "def456"}) {
		t.Fatalf("args = %v", got)
	}
	if ContainerTimesArgs(nil) != nil || ContainerTimesArgs([]protocol.DockerContainer{{ContainerID: "x y"}}) != nil {
		t.Fatal("nothing to read must give no command")
	}
	ApplyContainerTimes(containers, "abc123ffff 2026-11-15T01:02:03.123456789Z 0001-01-01T00:00:00Z\n"+
		"def456ffff 2026-11-14T08:00:00Z 2026-11-15T09:30:00.5+08:00\nnoise\n")
	if containers[0].StartedAt != "2026-11-15T01:02:03Z" || containers[0].FinishedAt != "" {
		t.Fatalf("running container: %+v", containers[0])
	}
	if containers[1].StartedAt != "2026-11-14T08:00:00Z" || containers[1].FinishedAt != "2026-11-15T01:30:00Z" {
		t.Fatalf("stopped container: %+v", containers[1])
	}
	if containers[2].StartedAt != "" {
		t.Fatal("an unsafe id must not be matched")
	}
}
