package web

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/sitemove"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/gin-gonic/gin"
)

// newSiteMove wires website moves (internal/sitemove) to the host channel,
// the Agent-to-Agent transfer and the certificate module.
func (s *Server) newSiteMove() *sitemove.Service {
	exec, transfers, coordinator := s.services.HostExec, s.services.Transfers, s.services.TransferCoordinator
	if exec == nil || transfers == nil || coordinator == nil {
		return nil
	}
	service := &sitemove.Service{
		Exec: func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
			result, err := exec.RunRoot(ctx, hosts.User{ID: "site-move", Role: "admin"}, hostID, wrapRoot(script), timeout)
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
				return fmt.Errorf("transfer %s ended %s %s", task.ID, done.Status, done.Error)
			}
			return nil
		},
	}
	if certs := s.services.SiteSSL; certs != nil {
		service.Adopt = certs.Adopt
	}
	return service
}

// wrapRoot runs a script as root where the account is not root already.
func wrapRoot(script string) string {
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' ` + shellQuoteWeb(script) + ` | $S sh`
}

func shellQuoteWeb(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

func registerSiteMoveRoutes(group *gin.RouterGroup, service *sitemove.Service, auditing *audit.Service) {
	group.POST(generated.GinPath("siteMove"), func(c *gin.Context) {
		var input struct {
			Action  string           `json:"action"`
			ID      string           `json:"id"`
			Request sitemove.Request `json:"request"`
		}
		principal, ok := adminInput(c, service != nil, &input)
		if !ok {
			return
		}
		switch input.Action {
		case "start":
			input.Request.UserID = principal.ID
			job, err := service.Start(input.Request)
			var problem sitemove.Problem
			if errors.As(err, &problem) {
				err = userProblem(problem.Text)
			}
			recordAdmin(c, auditing, principal, "website.move", input.Request.SourceHost, input.Request.Domain+" → "+input.Request.TargetHost, err)
			answer(c, gin.H{"job": job}, err)
		case "status":
			job, found := service.Get(input.ID)
			if !found {
				answer(c, nil, userProblem("迁移记录不存在（面板重启后会清空）"))
				return
			}
			answer(c, gin.H{"job": job}, nil)
		default:
			answer(c, nil, userProblem("invalid action"))
		}
	})
}
