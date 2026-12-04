package web

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/filedist"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/gin-gonic/gin"
)

// newFileDist wires file distribution (plan C-14) to the host channel and the
// Agent-to-Agent transfer. A run acts for the admin who saved the job, and a
// scheduled run stops when that account is no longer an active admin.
func (s *Server) newFileDist() *filedist.Service {
	exec, transfers, coordinator := s.services.HostExec, s.services.Transfers, s.services.TransferCoordinator
	if exec == nil || transfers == nil || coordinator == nil || s.services.Settings == nil || s.services.Settings.Store == nil {
		return nil
	}
	activeAdmin := func(ctx context.Context, userID string) bool {
		if s.services.Auth == nil {
			return false
		}
		account, err := s.services.Auth.User(ctx, userID)
		return err == nil && account.Role == hosts.RoleAdmin && account.Enabled
	}
	return &filedist.Service{
		Store: s.services.Settings.Store,
		Exec: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
			result, err := exec.RunRoot(ctx, hosts.User{ID: "file-distribution", Role: hosts.RoleAdmin}, hostID, wrapRoot(script), timeout)
			return result.Output, err
		},
		Copy: func(ctx context.Context, userID, sourceHost, sourcePath, targetHost, targetPath string, size int64, checksum string) error {
			task, err := transfers.Create(ctx, transfer.Task{UserID: userID, SourceType: "host", SourceHostID: sourceHost, SourcePath: sourcePath, DestinationType: "host", DestinationHostID: targetHost, DestinationPath: targetPath, Size: size, Checksum: checksum})
			if err != nil {
				return err
			}
			if _, err = transfers.Start(task.ID); err != nil {
				return err
			}
			if err = coordinator.Run(ctx, hosts.User{ID: userID, Role: hosts.RoleAdmin}, task.ID); err != nil {
				return err
			}
			if done, err := transfers.Get(ctx, task.ID); err != nil || done.Status != transfer.Success {
				return fmt.Errorf("transfer ended %s %s", done.Status, done.Error)
			}
			return nil
		},
		Allowed: func(ctx context.Context, userID, hostID string) bool {
			if !activeAdmin(ctx, userID) || s.services.Hosts == nil {
				return false
			}
			_, err := s.services.Hosts.ManagedHost(hosts.User{ID: userID, Role: hosts.RoleAdmin}, hostID)
			return err == nil
		},
		Record: func(userID, action, hostID, target string, err error) {
			event := audit.Event{UserID: userID, Role: hosts.RoleAdmin, Action: action, HostID: hostID, Target: target, Outcome: "success"}
			if err != nil {
				event.Outcome, event.Message = "failure", err.Error()
			}
			audit.RecordBestEffort(context.Background(), s.services.Audit, event)
		},
	}
}

// runFileDist starts the scheduled runs each minute.
func runFileDist(service *filedist.Service, stop <-chan struct{}) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			service.Tick(ctx)
			cancel()
		}
	}
}

func fileDistProblem(err error) error {
	switch {
	case errors.Is(err, filedist.ErrInvalid):
		return userProblem(err.Error())
	case errors.Is(err, filedist.ErrUnknown):
		return userProblem("这个分发不存在")
	case errors.Is(err, filedist.ErrRunning):
		return userProblem("这个分发正在运行")
	}
	return err
}

func registerFileDistRoutes(group *gin.RouterGroup, service *filedist.Service, auditing *audit.Service) {
	group.GET(generated.GinPath("fileDist.list"), func(c *gin.Context) {
		if _, ok := adminInput(c, service != nil, nil); !ok {
			return
		}
		jobs, err := service.List(c.Request.Context())
		answer(c, gin.H{"jobs": jobs}, err)
	})
	group.POST(generated.GinPath("fileDist.save"), func(c *gin.Context) {
		var input generated.V8FileDistInput
		principal, ok := adminInput(c, service != nil, &input)
		if !ok {
			return
		}
		job := filedist.Job{ID: input.ID, Name: input.Name, SourceHostID: input.SourceHostId, SourcePath: input.SourcePath, Targets: input.Targets, Destination: input.Destination, IntervalMinutes: input.IntervalMinutes, Paused: input.Paused}
		saved, err := service.Save(c.Request.Context(), principal.ID, job)
		err = fileDistProblem(err)
		recordAdmin(c, auditing, principal, "file.distribution.save", input.SourceHostId, input.Name, err)
		answer(c, gin.H{"job": saved}, err)
	})
	group.DELETE(generated.GinPath("fileDist.delete"), func(c *gin.Context) {
		principal, ok := adminInput(c, service != nil, nil)
		if !ok {
			return
		}
		err := fileDistProblem(service.Delete(c.Request.Context(), c.Param("distributionId")))
		recordAdmin(c, auditing, principal, "file.distribution.delete", "", c.Param("distributionId"), err)
		answer(c, nil, err)
	})
	group.POST(generated.GinPath("fileDist.run"), func(c *gin.Context) {
		principal, ok := adminInput(c, service != nil, nil)
		if !ok {
			return
		}
		job, err := service.Start(c.Request.Context(), c.Param("distributionId"), "manual")
		err = fileDistProblem(err)
		recordAdmin(c, auditing, principal, "file.distribution.run", job.SourceHostID, job.Name, err)
		answer(c, gin.H{"job": job}, err)
	})
}
