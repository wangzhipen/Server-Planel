package logship

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

type dockerEvent struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	TimeNano int64 `json:"timeNano"`
}

// DockerRecord is one parsed Docker event and its time in nanoseconds.
type DockerRecord struct {
	TimeNano int64
	Event    protocol.LogEvent
	Wanted   bool
}

var dockerContainerActions = map[string]bool{"create": true, "start": true, "stop": true, "kill": true, "restart": true, "destroy": true}

// ParseDockerEvents reads `docker events --format '{{json .}}'` output.
func ParseDockerEvents(output string) []DockerRecord {
	out := []DockerRecord{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw dockerEvent
		if json.Unmarshal([]byte(line), &raw) != nil || raw.TimeNano == 0 {
			continue
		}
		record := DockerRecord{TimeNano: raw.TimeNano}
		name := raw.Actor.Attributes["name"]
		short := raw.Actor.ID
		if len(short) > 12 {
			short = short[:12]
		}
		fields := map[string]string{"id": short}
		if image := raw.Actor.Attributes["image"]; image != "" {
			fields["image"] = image
		}
		if project := raw.Actor.Attributes["com.docker.compose.project"]; project != "" {
			fields["compose"] = project
		}
		action := raw.Action
		switch {
		case raw.Type == "container" && strings.HasPrefix(action, "exec_start"):
			command := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(action, "exec_start"), ":"))
			fields["command"] = audit.Redact(command)
			record.Event = ev(KindContainerExec, "", "", name, success, "docker exec into "+name+": "+fields["command"], fields)
			record.Wanted = true
		case raw.Type == "container" && dockerContainerActions[action]:
			fields["action"] = action
			if code := raw.Actor.Attributes["exitCode"]; code != "" {
				fields["exitCode"] = code
			}
			record.Event = ev(KindContainer, "", "", name, success, "container "+name+": "+action, fields)
			record.Wanted = true
		case raw.Type == "volume" && action == "destroy":
			record.Event = ev(KindVolumeRemoved, "", "", raw.Actor.ID, success, "volume removed: "+raw.Actor.ID, map[string]string{"driver": raw.Actor.Attributes["driver"]})
			record.Wanted = true
		case raw.Type == "image" && action == "delete":
			target := name
			if target == "" {
				target = short
			}
			record.Event = ev(KindImageRemoved, "", "", target, success, "image removed: "+target, fields)
			record.Wanted = true
		}
		if record.Wanted {
			record.Event.Time = time.Unix(0, raw.TimeNano).UTC().Format(time.RFC3339Nano)
		}
		out = append(out, record)
	}
	return out
}

// DockerCursor is the newest event time seen, as text for the state file.
func DockerCursor(timeNano int64) string { return strconv.FormatInt(timeNano, 10) }

// ParseDockerCursor reads a cursor back; 0 when there is none.
func ParseDockerCursor(cursor string) int64 {
	value, _ := strconv.ParseInt(strings.TrimSpace(cursor), 10, 64)
	return value
}
