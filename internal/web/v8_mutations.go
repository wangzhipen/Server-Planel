package web

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	mcpservice "github.com/dapenginfo/server-panel-v4/internal/mcp"
	appcenterv8service "github.com/dapenginfo/server-panel-v4/internal/service/appcenter"
	dockerv8service "github.com/dapenginfo/server-panel-v4/internal/service/docker"
)

// newStructuredMutationRunner connects MCP intent to typed V8 services. Each
// callback preserves the service layer's authorization, task and verification
// checks; no free-form command is accepted here.
func newStructuredMutationRunner(services Services, files *deploymentruntime.AgentFileWorkspace) *mcpservice.StructuredMutationRunner {
	callbacks := mcpservice.MutationCallbacks{Software: services.Software, Operations: services.Operations}
	if services.AppCenter != nil {
		callbacks.App = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			switch tool {
			case "app.install":
				input := appcenterv8service.InstallInput{TemplateID: stringArg(args, "templateId"), HostID: hostID, InstanceID: stringArg(args, "instanceId"), Name: stringArg(args, "name"), Ports: intMapArg(args, "ports"), Confirm: true}
				instance, deployment, err := services.AppCenter.Install(ctx, actor, input)
				return appMutationResult(instance, deployment, "install", err), err
			case "app.upgrade":
				instance, deployment, err := services.AppCenter.Upgrade(ctx, actor, stringArg(args, "instanceId"), true)
				return appMutationResult(instance, deployment, "upgrade", err), err
			case "app.rollback":
				instance, deployment, err := services.AppCenter.Rollback(ctx, actor, stringArg(args, "instanceId"), true)
				return appMutationResult(instance, deployment, "rollback", err), err
			case "app.uninstall":
				deleteData, _ := args["deleteData"].(bool)
				instance, deployment, err := services.AppCenter.Uninstall(ctx, actor, stringArg(args, "instanceId"), true, deleteData, deleteData)
				result := appMutationResult(instance, deployment, "uninstall", err)
				result["dataDeleted"] = deleteData
				return result, err
			default:
				return nil, mcpservice.ErrMutationUnavailable
			}
		}
	}
	if services.DatabaseService != nil {
		callbacks.Database = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			request := protocol.DatabaseRequest{Engine: stringArg(args, "engine"), Database: stringArg(args, "database"), AdminUsername: "root", Confirm: true}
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
			return map[string]any{"response": response, "source": source, "verified": err == nil && response.Success}, err
		}
	}
	if services.Operations != nil {
		callbacks.Website = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			action := strings.TrimPrefix(tool, "website.")
			request := protocol.OperationRequest{Area: "website", Action: action, Domain: stringArg(args, "domain"), Root: stringArg(args, "root"), Proxy: stringArg(args, "proxy"), Confirm: true}
			result, err := services.Operations.Run(ctx, actor, hostID, request)
			verified := err == nil
			verification := "operation acknowledged"
			if err == nil {
				status, statusErr := services.Operations.Run(ctx, actor, hostID, protocol.OperationRequest{Area: "website", Action: "status", Domain: request.Domain})
				if statusErr != nil {
					verified = false
					verification = "status check failed"
				} else {
					verification = strings.TrimSpace(status.Output)
				}
			}
			return map[string]any{"action": action, "source": result.Source, "output": result.Output, "verified": verified, "verification": verification}, err
		}
	}
	if files != nil {
		callbacks.File = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			roots := mutationRoots(services, actor, hostID)
			remotePath := validatedMutationPath(stringArg(args, "path"), roots)
			if remotePath == "" {
				return nil, errors.New("file path is outside the V8 allowed roots")
			}
			var err error
			switch tool {
			case "file.write":
				// Missing or empty data creates an empty file.
				data, _ := args["data"].(string)
				if len(data) > 256<<10 {
					return nil, errors.New("file content is larger than 256 KiB")
				}
				err = files.Write(ctx, actor, hostID, remotePath, []byte(data))
			case "file.mkdir":
				err = files.Mkdir(ctx, actor, hostID, remotePath)
			case "file.move":
				target := validatedMutationPath(stringArg(args, "target"), roots)
				if target == "" {
					return nil, errors.New("file target is outside the V8 allowed roots")
				}
				err = files.Move(ctx, actor, hostID, remotePath, target)
			case "file.delete":
				err = files.RemoveFile(ctx, actor, hostID, remotePath)
			default:
				return nil, mcpservice.ErrMutationUnavailable
			}
			verified := err == nil
			if verified {
				reader, ok := any(files).(deploymentruntime.FileStateReader)
				if !ok {
					verified = false
				} else if tool == "file.delete" {
					exists, verifyErr := reader.Exists(ctx, actor, hostID, remotePath)
					verified = verifyErr == nil && !exists
				} else if tool == "file.move" {
					sourceExists, sourceErr := reader.Exists(ctx, actor, hostID, remotePath)
					targetExists, targetErr := reader.Exists(ctx, actor, hostID, stringArg(args, "target"))
					verified = sourceErr == nil && targetErr == nil && !sourceExists && targetExists
				} else {
					exists, verifyErr := reader.Exists(ctx, actor, hostID, remotePath)
					verified = verifyErr == nil && exists
				}
			}
			return map[string]any{"path": remotePath, "operation": tool, "verified": verified}, err
		}
	}
	if services.DockerController != nil && services.TaskCenter != nil {
		callbacks.Docker = func(ctx context.Context, actor hosts.User, tool, hostID string, args map[string]any) (any, error) {
			action := strings.TrimPrefix(tool, "docker.container.")
			request := protocol.DockerRequest{Action: action, ContainerID: stringArg(args, "containerId"), Confirm: true}
			if action == "create" {
				request.ContainerName = stringArg(args, "containerName")
				request.ImageRef = stringArg(args, "imageRef")
				request.CommandProfile = "acceptance-hold"
				request.CPUMilli = intArg(args, "cpuMilli")
				request.MemoryMiB = intArg(args, "memoryMiB")
			}
			service := dockerv8service.NewService(services.DockerController, services.Hosts, services.TaskCenter, services.Audit)
			task, err := service.SubmitMutation(ctx, actor, hostID, request)
			if err != nil {
				return map[string]any{"hostId": hostID, "operation": action, "verified": false}, err
			}
			return map[string]any{"hostId": hostID, "operation": action, "taskId": task.ID, "task": task, "status": "ACCEPTED", "pending": true, "verified": false}, nil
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

func intArg(args map[string]any, key string) int {
	value, ok := args[key]
	if !ok {
		return 0
	}
	switch number := value.(type) {
	case int:
		return number
	case float64:
		if number == float64(int(number)) {
			return int(number)
		}
	}
	return 0
}

func appMutationResult(instance coreapp.AppInstance, deployment coreapp.AppDeployment, operation string, err error) map[string]any {
	result := map[string]any{"instance": instance, "deployment": deployment, "verified": false, "operation": operation}
	if err != nil {
		return result
	}
	status := strings.ToLower(strings.TrimSpace(deployment.Status))
	instanceStatus := strings.ToLower(strings.TrimSpace(instance.Status))
	if operation == "uninstall" {
		result["verified"] = status == "completed" && instanceStatus == coreapp.InstanceRemoved
	} else {
		result["verified"] = status == "completed" && (instanceStatus == coreapp.InstanceRunning || instanceStatus == coreapp.InstanceDegraded)
	}
	if !result["verified"].(bool) && strings.TrimSpace(deployment.TaskID) != "" {
		result["pending"] = true
		result["taskId"] = deployment.TaskID
	}
	return result
}

// mutationRoots returns the directories MCP file tools may change on a host:
// the same server-owned roots that bound the file manager, plus the panel's
// acceptance roots. Agent hosts additionally enforce their own allowed roots.
func mutationRoots(services Services, actor hosts.User, hostID string) []string {
	roots := []string{"/opt/server-panel/acceptance/v8", "/var/lib/server-panel/data"}
	if configured, ok := services.DirectFileRoots[hostID]; ok && len(configured) > 0 {
		roots = append(roots, configured...)
	} else {
		roots = append(roots, services.DirectFileRoots["*"]...)
	}
	if services.Hosts != nil {
		if host, err := services.Hosts.AuthorizeHost(actor, hostID); err == nil && strings.EqualFold(host.ConnectionMode, "agent") {
			roots = append(roots, "/")
		}
	}
	return roots
}

func validatedMutationPath(value string, roots []string) string {
	value = path.Clean(strings.TrimSpace(value))
	if value == "." || !path.IsAbs(value) || strings.Contains(value, "\x00") {
		return ""
	}
	for _, root := range roots {
		if path.Clean(root) == "/" {
			return value
		}
		root = path.Clean(root)
		if value == root || strings.HasPrefix(value, root+"/") {
			return value
		}
	}
	return ""
}
