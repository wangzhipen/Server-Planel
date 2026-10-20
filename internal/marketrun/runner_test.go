package marketrun

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

// hostJob serves a finished host job log in one status reply.
type hostJob struct {
	log      string
	launched bool
}

func (h *hostJob) Run(_ context.Context, _ hosts.User, _ string, request protocol.OperationRequest) (operations.Result, error) {
	switch request.Action {
	case "status":
		if request.Offset > 0 {
			return operations.Result{Output: "@@NEXT " + "999\n@@EXIT 0\n@@LOG\n"}, nil
		}
		return operations.Result{Output: "@@NEXT 999\n@@EXIT 0\n@@LOG\n" + h.log}, nil
	default:
		h.launched = true
		return operations.Result{Output: "@@STARTED 1"}, nil
	}
}

func TestResumeSkipsLinesAlreadyLogged(t *testing.T) {
	job := &hostJob{log: "@@STAGE downloading\nline one\nline two\n@@STAGE installing\nWARN: careful\nline three\n@@RESULT version=1.2\n"}
	runner := &Runner{Ops: job, Poll: time.Millisecond}
	var logged []string
	var stages []string
	task := software.Task{ID: "t1", Operation: "install", Software: "market:redis", Version: "7"}
	summary, err := runner.ResumeMarket(context.Background(), hosts.User{ID: "u", Role: "admin"}, hosts.Host{ID: "h"}, task, 3,
		func(stream, message string) error { logged = append(logged, stream+":"+message); return nil },
		func(stage string) error { stages = append(stages, stage); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if job.launched {
		t.Fatal("resume must not launch the job again")
	}
	want := []string{"stage:installing", "warning:WARN: careful", "stdout:line three"}
	if strings.Join(logged[:3], "|") != strings.Join(want, "|") {
		t.Fatalf("logged = %q", logged)
	}
	if strings.Join(stages, ",") != "downloading,installing" {
		t.Fatalf("stages = %q", stages)
	}
	if !strings.Contains(summary, "1.2") {
		t.Fatalf("summary = %q", summary)
	}
}
