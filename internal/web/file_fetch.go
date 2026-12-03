package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/urlfetch"
	"github.com/gin-gonic/gin"
)

// registerFileFetchRoutes downloads a URL to a folder on a host
// (internal/urlfetch): "start" begins it there, "status" follows it.
func registerFileFetchRoutes(group *gin.RouterGroup, exec func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error), auditing *audit.Service) {
	group.POST(generated.GinPath("files.fetch"), func(c *gin.Context) {
		var input struct {
			Action    string `json:"action"`
			URL       string `json:"url"`
			Directory string `json:"directory"`
			Name      string `json:"name"`
			ID        string `json:"id"`
		}
		principal, ok := adminInput(c, exec != nil, &input)
		if !ok {
			return
		}
		hostID := c.Param("hostId")
		user := hosts.User{ID: principal.ID, Role: principal.Role}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
		defer cancel()
		switch input.Action {
		case "start":
			name, err := urlfetch.Check(input.URL, input.Directory, input.Name)
			var problem urlfetch.Problem
			if errors.As(err, &problem) {
				answer(c, nil, userProblem(string(problem)))
				return
			}
			raw := make([]byte, 8)
			_, _ = rand.Read(raw)
			id := hex.EncodeToString(raw)
			result, err := exec(ctx, user, hostID, urlfetch.StartScript(id, strings.TrimSpace(input.URL), input.Directory, name), 40*time.Second)
			output := strings.TrimSpace(result.Output)
			if err == nil && strings.Contains(output, "__FAILED__ ") {
				_, reason, _ := strings.Cut(output, "__FAILED__ ")
				err = userProblem(lastLines(reason, 1))
			} else if err == nil && !strings.Contains(output, "__STARTED__") {
				err = userProblem("主机没有开始下载：" + lastLines(output, 1))
			}
			recordAdmin(c, auditing, principal, "file.fetch", hostID, urlfetch.Describe(input.URL, input.Directory, name), err)
			answer(c, gin.H{"id": id, "name": name}, err)
		case "status":
			if !urlfetch.ValidID(input.ID) {
				answer(c, nil, userProblem("invalid id"))
				return
			}
			result, err := exec(ctx, user, hostID, urlfetch.StatusScript(input.ID), 30*time.Second)
			if err != nil {
				answer(c, nil, err)
				return
			}
			answer(c, gin.H{"status": urlfetch.ParseStatus(result.Output)}, nil)
		default:
			answer(c, nil, userProblem("invalid action"))
		}
	})
}
