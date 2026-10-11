package dockerbroker

import (
	"encoding/json"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
	"path"
	"strconv"
)

// ManagedContainerPlan shares the exact image, port, mount and resource policy
// with managed projects. It produces an argv vector; nothing invokes a host shell.
func ManagedContainerPlan(r protocol.DockerRequest, p ProjectPolicy, root string) (args []string, budget []byte, directory string, err error) {
	if dockerpolicy.ValidateManagedCreate(r) != nil || p.Validate() != nil {
		return nil, nil, "", ErrDenied
	}
	name, err := ProjectRuntimeName(r.ProjectOwner, r.ContainerName)
	if err != nil {
		return nil, nil, "", err
	}
	directory = path.Join(root, "containers", name)
	service := map[string]any{"image": r.ImageRef, "cpus": float64(r.CPUMilli) / 1000, "mem_limit": fmt.Sprintf("%dm", r.MemoryMiB), "user": "65534:65534"}
	if len(r.Command) > 0 {
		service["command"] = r.Command
	}
	if len(r.Ports) > 0 {
		service["ports"] = r.Ports
	}
	if r.DataTarget != "" {
		service["volumes"] = []string{"./data:" + r.DataTarget + ":rw"}
	}
	document, _ := json.Marshal(map[string]any{"services": map[string]any{"container": service}})
	budget, err = canonicalizeProjectWithFiles(document, name, directory, directory+"/files", p)
	if err != nil {
		return nil, nil, "", err
	}
	args = []string{"create", "--name", r.ContainerName, "--label", ManagedLabel + "=" + ManagedValue, "--label", OwnerLabel + "=" + OwnerValue, "--label", "com.server-panel.container=" + name,
		"--cpus", strconv.FormatFloat(float64(r.CPUMilli)/1000, 'f', 3, 64), "--memory", fmt.Sprintf("%dm", r.MemoryMiB), "--pids-limit", "128", "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=16m", "--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--user", "65534:65534", "--network", "bridge"}
	for _, port := range r.Ports {
		args = append(args, "--publish", port)
	}
	if r.DataTarget != "" {
		args = append(args, "--volume", directory+"/data:"+r.DataTarget+":rw")
	}
	args = append(args, r.ImageRef)
	args = append(args, r.Command...)
	return args, budget, directory, nil
}
