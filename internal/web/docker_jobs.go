package web

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hostjob"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

// registerDockerJobRoutes runs the Docker work that can outlast one host
// command (internal/hostjob): building an image from a folder, saving an
// image to a file and loading images from one. "status" follows a job.
func registerDockerJobRoutes(group *gin.RouterGroup, exec func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error), auditing *audit.Service) {
	group.POST(generated.GinPath("docker.jobs"), func(c *gin.Context) {
		var input struct {
			Action     string `json:"action"`
			ID         string `json:"id"`
			Context    string `json:"context"`
			Dockerfile string `json:"dockerfile"`
			Tag        string `json:"tag"`
			NoCache    bool   `json:"noCache"`
			Pull       bool   `json:"pull"`
			Image      string `json:"image"`
			Directory  string `json:"directory"`
			Name       string `json:"name"`
			File       string `json:"file"`
			// From asks for the log from this byte on (incremental).
			From *int64 `json:"from"`
		}
		principal, ok := adminInput(c, exec != nil, &input)
		if !ok {
			return
		}
		hostID := c.Param("hostId")
		user := hosts.User{ID: principal.ID, Role: principal.Role}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
		defer cancel()
		if input.Action == "status" {
			if !hostjob.ValidID(input.ID) {
				answer(c, nil, userProblem("invalid id"))
				return
			}
			if input.From != nil {
				result, err := exec(ctx, user, hostID, wrapRoot(hostjob.LogScript(input.ID, *input.From)), 30*time.Second)
				if err != nil {
					answer(c, nil, err)
					return
				}
				answer(c, gin.H{"status": hostjob.ParseLog(result.Output, *input.From)}, nil)
				return
			}
			result, err := exec(ctx, user, hostID, wrapRoot(hostjob.StatusScript(input.ID)), 30*time.Second)
			if err != nil {
				answer(c, nil, err)
				return
			}
			answer(c, gin.H{"status": hostjob.ParseStatus(result.Output)}, nil)
			return
		}
		var (
			pre, body, target, action, subject string
			err                                error
		)
		switch input.Action {
		case "build":
			build := hostjob.DockerBuild{Context: strings.TrimSpace(input.Context), Dockerfile: strings.TrimSpace(input.Dockerfile), Tag: strings.TrimSpace(input.Tag), NoCache: input.NoCache, Pull: input.Pull}
			pre, body, err = hostjob.BuildScripts(build)
			action, subject = "docker.build", build.Tag+" ← "+build.Context
		case "save":
			pre, body, target, err = hostjob.SaveScripts(strings.TrimSpace(input.Image), strings.TrimSpace(input.Directory), strings.TrimSpace(input.Name))
			action, subject = "docker.save", input.Image+" → "+target
		case "load":
			pre, body, err = hostjob.LoadScripts(strings.TrimSpace(input.File))
			action, subject = "docker.load", input.File
		default:
			answer(c, nil, userProblem("invalid action"))
			return
		}
		var problem hostjob.Problem
		if errors.As(err, &problem) {
			answer(c, nil, userProblem(string(problem)))
			return
		}
		id := hostjob.NewID()
		result, err := exec(ctx, user, hostID, wrapRoot(hostjob.StartScript(id, pre, body)), 40*time.Second)
		output := strings.TrimSpace(result.Output)
		if err == nil {
			if reason, failed := hostjob.Failed(output); failed {
				err = userProblem(reason)
			} else if !strings.Contains(output, "__STARTED__") {
				err = userProblem("主机没有开始这个任务：" + lastLines(output, 1))
			}
		}
		recordAdmin(c, auditing, principal, action, hostID, subject, err)
		answer(c, gin.H{"id": id, "target": target}, err)
	})
}
