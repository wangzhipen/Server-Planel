package web

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	mcpservice "github.com/dapenginfo/server-panel-v4/internal/mcp"
	appcenterv8service "github.com/dapenginfo/server-panel-v4/internal/service/appcenter"
)

// newStructuredMutationRunner is the only place where MCP mutating intent is
// connected to V8 domains. Each closure calls a typed service that performs
// its own permission, host ownership, task and executor checks.
func newStructuredMutationRunner(services Services, files *deploymentruntime.AgentFileWorkspace) *mcpservice.StructuredMutationRunner {
	callbacks := mcpservice.MutationCallbacks{Software: services.Software, Operations: services.Operations}
	if services.AppCenter != nil {
		callbacks.App = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			switch tool {
			case "app.install":
				input := appcenterv8service.InstallInput{TemplateID: stringArg(args, "templateId"), HostID: hostID, InstanceID: stringArg(args, "instanceId"), Name: stringArg(args, "name"), Ports: intMapArg(args, "ports"), Confirm: true}
				instance, deployment, err := services.AppCenter.Install(ctx, actor, input)
				return map[string]any{"instance": instance, "deployment": deployment, "verified": err == nil}, err
			case "app.upgrade":
				instance, deployment, err := services.AppCenter.Upgrade(ctx, actor, stringArg(args, "instanceId"), true)
				return map[string]any{"instance": instance, "deployment": deployment, "verified": err == nil}, err
			case "app.rollback":
				instance, deployment, err := services.AppCenter.Rollback(ctx, actor, stringArg(args, "instanceId"), true)
				return map[string]any{"instance": instance, "deployment": deployment, "verified": err == nil}, err
			case "app.uninstall":
				deleteData, _ := args["deleteData"].(bool)
				instance, deployment, err := services.AppCenter.Uninstall(ctx, actor, stringArg(args, "instanceId"), true, deleteData, deleteData)
				return map[string]any{"instance": instance, "deployment": deployment, "verified": err == nil, "dataDeleted": deleteData}, err
			default:
				return nil, mcpservice.ErrMutationUnavailable
			}
		}
	}
	if services.DatabaseService != nil {
		callbacks.Database = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			engine := stringArg(args, "engine")
			database := stringArg(args, "database")
			request := protocol.DatabaseRequest{Engine: engine, Database: database, AdminUsername: "root", Confirm: true}
			switch tool {
			case "database.create":
				request.Action = "create_database"
			case "database.backup":
				request.Action, request.BackupPath = "backup", stringArg(args, "backupPath")
			case "database.restore":
				request.Action, request.RestoreDatabase, request.BackupPath, request.ExpectedSHA256 = "restore", stringArg(args, "restoreDatabase"), stringArg(args, "backupPath"), stringArg(args, "expectedSha256")
			default:
				return nil, mcpservice.ErrMutationUnavailable
			}
			response, source, err := services.DatabaseService.Execute(ctx, actor, hostID, request)
			return map[string]any{"response": response, "source": source, "verified": err == nil}, err
		}
	}
	if services.Operations != nil {
		callbacks.Website = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			action := strings.TrimPrefix(tool, "website.")
			request := protocol.OperationRequest{Area: "website", Action: action, Domain: stringArg(args, "domain"), Root: stringArg(args, "root"), Proxy: stringArg(args, "proxy"), Confirm: true}
			result, err := services.Operations.Run(ctx, actor, hostID, request)
			return map[string]any{"action": action, "source": result.Source, "output": result.Output, "verified": err == nil}, err
		}
	}
	if files != nil {
		callbacks.File = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			remotePath := validatedMutationPath(stringArg(args, "path"))
			if remotePath == "" {
				return nil, errors.New("file path is outside the V8 allowed roots")
			}
			var err error
			switch tool {
			case "file.write":
				data, ok := args["data"].(string)
				if !ok || len(data) == 0 || len(data) > 256<<10 {
					return nil, errors.New("file content is invalid")
				}
				err = files.Write(ctx, actor, hostID, remotePath, []byte(data))
			case "file.mkdir":
				err = files.Mkdir(ctx, actor, hostID, remotePath)
			case "file.move":
				target := validatedMutationPath(stringArg(args, "target"))
				if target == "" {
					return nil, errors.New("file target is outside the V8 allowed roots")
				}
				err = files.Move(ctx, actor, hostID, remotePath, target)
			case "file.delete":
				err = files.RemoveFile(ctx, actor, hostID, remotePath)
			default:
				return nil, mcpservice.ErrMutationUnavailable
			}
			return map[string]any{"path": remotePath, "operation": tool, "verified": err == nil}, err
		}
	}
	return mcpservice.NewStructuredMutationRunner(callbacks)
}

func stringArg(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return strings.TrimSpace(value)
}

func intMapArg(args map[string]any, key string) map[string]int {
	result := map[string]int{}
	values, _ := args[key].(map[string]any)
	for name, value := range values {
		switch number := value.(type) {
		case float64:
			if number == float64(int(number)) && number >= 1 && number <= 65535 {
				result[name] = int(number)
			}
		case int:
			if number >= 1 && number <= 65535 {
				result[name] = number
			}
		}
	}
	return result
}

func validatedMutationPath(value string) string {
	value = path.Clean(strings.TrimSpace(value))
	if value == "." || !path.IsAbs(value) || strings.Contains(value, "\x00") {
		return ""
	}
	for _, root := range []string{"/opt/server-panel/acceptance/v7", "/var/lib/server-panel/data"} {
		root = path.Clean(root)
		if value == root || strings.HasPrefix(value, root+"/") {
			return value
		}
	}
	return ""
}
