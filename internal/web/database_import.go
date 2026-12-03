package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

// registerDatabaseImportRoutes imports an uploaded .sql/.sql.gz file into a
// database. The browser uploads the file to /var/tmp/sp-import-<id>.sql(.gz)
// over the host file channel ("prepare" names it), "start" runs the import
// detached on the host and "status" follows it.
func registerDatabaseImportRoutes(group *gin.RouterGroup, exec *hostexec.Executor, resolver *credentials.Resolver, auditing *audit.Service) {
	group.POST(generated.GinPath("database.import"), func(c *gin.Context) {
		var input struct {
			Action       string `json:"action"`
			Engine       string `json:"engine"`
			Port         int    `json:"port"`
			CredentialID string `json:"credentialId"`
			Database     string `json:"database"`
			ID           string `json:"id"`
			Compressed   bool   `json:"compressed"`
			Confirm      bool   `json:"confirm"`
		}
		principal, ok := adminInput(c, exec != nil && resolver != nil, &input)
		if !ok {
			return
		}
		hostID := c.Param("hostId")
		user := hosts.User{ID: principal.ID, Role: principal.Role}
		switch input.Action {
		case "prepare":
			buffer := make([]byte, 8)
			_, _ = rand.Read(buffer)
			id := hex.EncodeToString(buffer)
			answer(c, gin.H{"id": id, "file": database.ImportFile(id, input.Compressed)}, nil)
		case "start":
			file := database.ImportFile(input.ID, input.Compressed)
			engine := database.NormalizeEngine(input.Engine)
			if !input.Confirm {
				answer(c, nil, userProblem("导入前需要确认"))
				return
			}
			if input.Port == 0 {
				input.Port = 3306
				if engine == "postgresql" {
					input.Port = 5432
				}
			}
			secret, err := resolver.ResolveForUser(strings.TrimSpace(input.CredentialID), principal.ID, principal.Role)
			if err != nil {
				answer(c, nil, userProblem("数据库连接凭据不可用"))
				return
			}
			script, err := database.ImportScript(engine, input.Port, secret.Username, input.Database, file)
			if err != nil {
				answer(c, nil, userProblem("导入参数不正确"))
				return
			}
			env := map[string]string{}
			if secret.Password != "" {
				if engine == "postgresql" {
					env["PGPASSWORD"] = secret.Password
				} else {
					env["MYSQL_PWD"] = secret.Password
				}
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), time.Minute)
			defer cancel()
			result, err := exec.RunWithSecretEnv(ctx, user, hostID, script, env, time.Minute)
			output := strings.TrimSpace(result.Output)
			if err == nil && strings.HasPrefix(output, "__FAILED__ ") {
				err = userProblem(strings.TrimPrefix(output, "__FAILED__ "))
			} else if err == nil && !strings.Contains(output, "__STARTED__") {
				err = userProblem("主机没有开始导入：" + lastLines(output, 1))
			}
			recordAdmin(c, auditing, principal, "database.import", hostID, engine+":"+input.Database, err)
			answer(c, gin.H{"id": input.ID}, err)
		case "status":
			if database.ImportID(database.ImportFile(input.ID, false)) == "" {
				answer(c, nil, userProblem("导入参数不正确"))
				return
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
			defer cancel()
			result, err := exec.RunRoot(ctx, user, hostID, database.ImportStatusScript(input.ID), 30*time.Second)
			if err != nil {
				answer(c, nil, err)
				return
			}
			state, detail := database.ImportState(result.Output)
			answer(c, gin.H{"state": state, "detail": detail}, nil)
		default:
			answer(c, nil, userProblem("invalid action"))
		}
	})
}
