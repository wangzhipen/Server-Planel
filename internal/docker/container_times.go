package docker

import (
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// docker ps says only "Up 3 hours" as of the moment it ran, so a list read
// earlier showed a frozen age. The list is followed by one read-only docker
// inspect for when each container started and stopped, and the page counts
// from those (item 9 of the r391 optimisation list).

// ContainerTimesFormat prints one container's id, start and finish per line.
const ContainerTimesFormat = "{{.Id}} {{.State.StartedAt}} {{.State.FinishedAt}}"

// ContainerTimesArgs are the docker arguments that read the times of the
// listed containers, or nil when there is nothing to read.
func ContainerTimesArgs(containers []protocol.DockerContainer) []string {
	args := []string{"inspect", "--format", ContainerTimesFormat}
	for _, item := range containers {
		if safeIdentifier(item.ContainerID) {
			args = append(args, item.ContainerID)
		}
	}
	if len(args) == 3 {
		return nil
	}
	return args
}

// ApplyContainerTimes fills StartedAt and FinishedAt from docker inspect
// output. docker ps shows a short id, inspect the full one. Docker's zero
// time (a container that never ran or never stopped) is left empty.
func ApplyContainerTimes(containers []protocol.DockerContainer, output string) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		for index := range containers {
			id := containers[index].ContainerID
			if id == "" || !strings.HasPrefix(fields[0], id) {
				continue
			}
			containers[index].StartedAt = dockerTime(fields[1])
			containers[index].FinishedAt = dockerTime(fields[2])
		}
	}
}

func dockerTime(value string) string {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || parsed.Year() < 2000 {
		return ""
	}
	return parsed.UTC().Format(time.RFC3339)
}
