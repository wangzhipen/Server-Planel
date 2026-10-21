package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Task locks keep long operations apart: a lock is "ns/<namespace>" (the
// whole project) or "ns/<namespace>/<Kind>/<name>" (one object). Two
// running tasks may not hold overlapping locks, and while a task that
// freezes its locks runs, the panel's own changes to those objects are
// blocked (BLOCK_TASK_RUNNING). The locked workload also carries the
// taskAnnotation, so people using kubectl see that the panel is working on
// it.
const taskAnnotation = "server-panel.io/task"

func namespaceLock(namespace string) string { return "ns/" + namespace }

func objectLock(namespace, kind, name string) string {
	return "ns/" + namespace + "/" + kind + "/" + name
}

func locksOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// lockedBy returns the first running task holding a lock that overlaps
// one of locks (frozen only: tasks that freeze their objects).
func lockedBy(tasks []Task, locks []string, frozenOnly bool) *Task {
	for i := range tasks {
		if frozenOnly && (!tasks[i].Freeze || time.Now().Before(tasks[i].StartAt)) {
			continue
		}
		for _, held := range tasks[i].Locks {
			for _, lock := range locks {
				if locksOverlap(held, lock) {
					return &tasks[i]
				}
			}
		}
	}
	return nil
}

// taskChecks blocks changes to objects a running task works on.
func (s *Service) taskChecks(ctx context.Context, cluster Cluster, objects []map[string]any) []Finding {
	tasks, err := s.Store.tasks(ctx, cluster.ID, "running")
	if err != nil || len(tasks) == 0 {
		return nil
	}
	var out []Finding
	for i, object := range objects {
		namespace := str(object, "metadata", "namespace")
		if namespace == "" {
			continue
		}
		kind, name := str(object, "kind"), str(object, "metadata", "name")
		if task := lockedBy(tasks, []string{objectLock(namespace, kind, name)}, true); task != nil {
			out = append(out, Finding{Index: i, Kind: kind, Namespace: namespace, Name: name, Code: "BLOCK_TASK_RUNNING",
				Zh: fmt.Sprintf("任务「%s」正在处理它，完成或取消后再修改", task.Title),
				En: fmt.Sprintf("The task %q is working on it; change it after the task finishes or is cancelled", task.Title)})
		}
	}
	return out
}

// markTask sets (or, with an empty task ID, removes) the task annotation
// on the workloads a task locks; best effort.
func (t *taskContext) markTask(ctx context.Context, taskID string) {
	for _, lock := range t.task.Locks {
		parts := strings.Split(lock, "/")
		if len(parts) != 4 {
			continue
		}
		plural := map[string]string{"Deployment": "deployments", "StatefulSet": "statefulsets", "DaemonSet": "daemonsets"}[parts[2]]
		resource, ok := LookupResource(plural)
		if !ok {
			continue
		}
		var value any
		if taskID != "" {
			value = t.task.Kind + ":" + taskID
		}
		body, _ := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{taskAnnotation: value}}})
		_ = t.client.Do(ctx, Request{Method: "PATCH", Path: resource.Path(parts[1], parts[3]), Body: body, ContentType: "application/merge-patch+json", As: panelIdentity}, nil)
	}
}
