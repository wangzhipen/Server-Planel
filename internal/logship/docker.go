package logship

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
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

const (
	execWindow = time.Hour
	execFirst  = 3
	execKeys   = 512
)

// ExecRepeats folds a command that runs in one container over and over: the
// first few in an hour are reported, and then one an hour with how many ran
// since. A shell is always reported: what is done in it is not in its command.
type ExecRepeats struct {
	mu   sync.Mutex
	seen map[string]*execRepeat
}

type execRepeat struct {
	start       int64
	count, held int
	frequent    bool
}

var bareShell = regexp.MustCompile(`^(/\S*/)?(ba|a|da|z|k|c|fi)?sh( -(i|l|il|li|-login))?$`)

// keep reports whether an event is to be shipped.
func (r *ExecRepeats) keep(record *DockerRecord) bool {
	command := record.Event.Fields["command"]
	if r == nil || record.Event.Kind != KindContainerExec || bareShell.MatchString(command) {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[string]*execRepeat{}
	}
	key := record.Event.Fields["id"] + "\x00" + command
	item := r.seen[key]
	if item == nil {
		if len(r.seen) >= execKeys {
			for old, value := range r.seen {
				if record.TimeNano-value.start > 2*int64(execWindow) {
					delete(r.seen, old)
				}
			}
			if len(r.seen) >= execKeys {
				return true
			}
		}
		item = &execRepeat{start: record.TimeNano}
		r.seen[key] = item
	}
	if elapsed := record.TimeNano - item.start; elapsed >= int64(execWindow) {
		held := item.held
		*item = execRepeat{start: record.TimeNano, frequent: held > 0 && elapsed < 2*int64(execWindow)}
		if held > 0 {
			record.Event.Fields["repeated"] = strconv.Itoa(held)
			record.Event.Message += " (" + strconv.Itoa(held) + " more like it before this one)"
		}
	}
	item.count++
	if item.count == 1 || !item.frequent && item.count <= execFirst {
		return true
	}
	item.held++
	return false
}
