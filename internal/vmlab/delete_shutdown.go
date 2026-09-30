package vmlab

import (
	"context"
	"strings"
	"time"
)

// The shutdown request may outlive its executor RPC. Continue observing the
// same domain in the accepted Task; never repeat a mutation or force power off.
func (s *Service) waitForDeleteShutdown(ctx context.Context, id string, limit, interval time.Duration) (ExecutorResponse, error) {
	waitCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		actual, err := s.Executor.Call(waitCtx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: id})
		if err == nil && actual.Success {
			if executorStopped(actual.State) || strings.EqualFold(actual.State, "absent") {
				actual.State = "stopped"
				return actual, nil
			}
			if !strings.EqualFold(actual.State, "running") && !strings.EqualFold(actual.State, "in shutdown") && !strings.EqualFold(actual.State, "shutdown") {
				return ExecutorResponse{}, ErrConflict
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return ExecutorResponse{}, waitCtx.Err()
		case <-timer.C:
		}
	}
}
