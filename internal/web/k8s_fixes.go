package web

import (
	"context"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

// k8sFixer runs the trust ladder's K8s fixes (design KC2) as tasks: the
// remedy service follows the task, then waits for the alert to clear.
type k8sFixer struct {
	clusters *k8s.Service
	tasks    *taskcenter.Service
}

func (f k8sFixer) Start(ctx context.Context, user hosts.User, name, action string, event alerthub.Event) (taskcenter.Task, error) {
	task, err := f.tasks.Create(ctx, taskcenter.Task{ID: uuid.NewString(), UserID: user.ID, Source: taskcenter.SourceK8s, HostID: event.HostID, Name: name, Message: event.Title})
	if err != nil {
		return taskcenter.Task{}, err
	}
	say := func(line string) {
		logCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = f.tasks.AddLog(logCtx, task.UserID, "admin", task.ID, "stdout", line)
	}
	if err := f.tasks.Run(ctx, task, func(work context.Context) error {
		return f.clusters.Fix(work, user, action, event.Key, say)
	}); err != nil {
		persist, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = f.tasks.Transition(persist, task.UserID, "admin", task.ID, taskcenter.Failed, "K8s fix could not start")
		return taskcenter.Task{}, err
	}
	return task, nil
}
