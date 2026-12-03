package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/mongoadmin"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// registerMongoRoutes serves the MongoDB manager of a host: anyone who can
// see the host may read, changes are for administrators.
func registerMongoRoutes(group *gin.RouterGroup, service *mongoadmin.Service, resolver *credentials.Resolver, auditing *audit.Service) {
	group.POST(generated.GinPath("database.mongo"), func(c *gin.Context) {
		principal, ok := server.CurrentPrincipal(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
			return
		}
		var input struct {
			mongoadmin.Request
			Conn struct {
				mongoadmin.Conn
				CredentialID string `json:"credentialId"`
			} `json:"conn"`
			NewPassword string `json:"newPassword"`
			Confirm     bool   `json:"confirm"`
		}
		if service == nil {
			answer(c, nil, errors.New("this function is unavailable"))
			return
		}
		if c.ShouldBindJSON(&input) != nil {
			answer(c, nil, userProblem("invalid request body"))
			return
		}
		change := mongoadmin.Changes[input.Action]
		if change && principal.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
			return
		}
		if change && !input.Confirm {
			answer(c, nil, userProblem("修改需要确认"))
			return
		}
		conn := input.Conn.Conn
		if id := strings.TrimSpace(input.Conn.CredentialID); id != "" {
			if resolver == nil {
				answer(c, nil, errors.New("credentials are unavailable"))
				return
			}
			secret, err := resolver.ResolveForUser(id, principal.ID, principal.Role)
			if err != nil {
				answer(c, nil, userProblem("数据库连接凭据不可用"))
				return
			}
			conn.Username, conn.Password = secret.Username, secret.Password
		}
		input.Request.NewPassword = input.NewPassword
		hostID := c.Param("hostId")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 50*time.Second)
		defer cancel()
		result, err := service.Do(ctx, hosts.User{ID: principal.ID, Role: principal.Role}, hostID, conn, input.Request)
		if errors.Is(err, mongoadmin.ErrInvalid) || errors.Is(err, mongoadmin.ErrNoClient) || errors.Is(err, mongoadmin.ErrFailed) {
			err = userProblem(strings.TrimPrefix(strings.TrimPrefix(err.Error(), mongoadmin.ErrInvalid.Error()+": "), "mongodb: "))
		}
		if change {
			target := input.DB
			if input.Collection != "" {
				target += "." + input.Collection
			}
			if input.Name != "" {
				target += " " + input.Name
			}
			recordAdmin(c, auditing, principal, "mongo."+input.Action, hostID, target, err)
		}
		answer(c, gin.H{"result": result}, err)
	})
}
