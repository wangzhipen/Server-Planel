package logship

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// OpsPod collects the container logs of every Pod of one namespace on this
// node from /var/log/pods (log audit LA6). The lines stay on the panel after
// the Pod is gone, so a deleted Pod's logs can still be searched.
const OpsPod = "pod"

// PodLogRoot is where the kubelet writes container logs.
var PodLogRoot = "/var/log/pods"

var namespaceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

const (
	maxPodFiles   = 200
	podStartBack  = 16 << 10
	podCycleBytes = 4 << 20
)

// PodCollector follows /var/log/pods/<namespace>_<pod>_<uid>/<container>/N.log.
// Its cursor is a JSON map from file (relative to the root) to "id|offset".
type PodCollector struct {
	Namespace string
	Root      string
}

func (c *PodCollector) Source() string { return OpsPod + ":" + c.Namespace }

type podFile struct {
	rel       string
	pod       string
	container string
}

func (c *PodCollector) root() string {
	if c.Root != "" {
		return c.Root
	}
	return PodLogRoot
}

func (c *PodCollector) files() []podFile {
	dirs, _ := filepath.Glob(filepath.Join(c.root(), c.Namespace+"_*"))
	out := []podFile{}
	for _, dir := range dirs {
		// <namespace>_<pod>_<uid>: pod names have no "_".
		parts := strings.Split(filepath.Base(dir), "_")
		if len(parts) != 3 || parts[0] != c.Namespace {
			continue
		}
		logs, _ := filepath.Glob(filepath.Join(dir, "*", "*.log"))
		for _, file := range logs {
			rel, err := filepath.Rel(c.root(), file)
			if err != nil {
				continue
			}
			out = append(out, podFile{rel: filepath.ToSlash(rel), pod: parts[1], container: filepath.Base(filepath.Dir(file))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	if len(out) > maxPodFiles {
		out = out[len(out)-maxPodFiles:]
	}
	return out
}

func (c *PodCollector) Collect(ctx context.Context, cursor string, now time.Time) (Result, error) {
	previous := map[string]string{}
	first := cursor == ""
	if !first {
		_ = json.Unmarshal([]byte(cursor), &previous)
	}
	next := map[string]string{}
	events := []protocol.LogEvent{}
	budget := int64(podCycleBytes)
	for _, item := range c.files() {
		if ctx.Err() != nil {
			break
		}
		path := filepath.Join(c.root(), filepath.FromSlash(item.rel))
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		id := fileID(info)
		var offset int64
		skipPartial := false
		if saved, ok := previous[item.rel]; ok {
			savedID, savedOffset, _ := strings.Cut(saved, "|")
			if savedID == id {
				offset, _ = strconv.ParseInt(savedOffset, 10, 64)
				if info.Size() < offset {
					offset = 0
				}
			}
		} else if first {
			// The first collection shows recent lines, not whole histories.
			offset = max(info.Size()-podStartBack, 0)
			skipPartial = offset > 0
		}
		if budget <= 0 || info.Size() == offset {
			next[item.rel] = id + "|" + strconv.FormatInt(offset, 10)
			continue
		}
		read, lines := readLines(path, offset, min(budget, 2<<20))
		budget -= read
		if skipPartial && len(lines) > 0 {
			lines = lines[1:]
		}
		for _, line := range lines {
			if event, ok := podLine(line, item, now); ok {
				events = append(events, event)
			}
		}
		next[item.rel] = id + "|" + strconv.FormatInt(offset+read, 10)
	}
	data, _ := json.Marshal(next)
	return Result{Events: events, Cursor: string(data), Mode: "pods:" + c.Namespace}, nil
}

// readLines reads whole lines from offset, at most limit bytes; read is how
// far the offset moves.
func readLines(path string, offset, limit int64) (int64, []string) {
	file, err := os.Open(path)
	if err != nil {
		return 0, nil
	}
	defer file.Close()
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return 0, nil
	}
	chunk, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return 0, nil
	}
	end := bytes.LastIndexByte(chunk, '\n')
	if end < 0 {
		if int64(len(chunk)) == limit {
			return int64(len(chunk)), nil
		}
		return 0, nil
	}
	lines := strings.Split(string(chunk[:end]), "\n")
	return int64(end + 1), lines
}

// podLine parses one CRI log line:
// "2026-11-18T10:00:00.123456789+08:00 stdout F message".
func podLine(line string, item podFile, now time.Time) (protocol.LogEvent, bool) {
	line = strings.TrimRight(line, "\r")
	stamp, rest, ok := strings.Cut(line, " ")
	if !ok {
		return protocol.LogEvent{}, false
	}
	stream, rest, ok := strings.Cut(rest, " ")
	if !ok {
		return protocol.LogEvent{}, false
	}
	_, message, ok := strings.Cut(rest, " ")
	if !ok || strings.TrimSpace(message) == "" {
		return protocol.LogEvent{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		at = now
	}
	_ = stream
	return protocol.LogEvent{
		Time:     at.UTC().Format(time.RFC3339Nano),
		Severity: LineLevel(message),
		Message:  clipLine(item.pod + "/" + item.container + ": " + message),
	}, true
}
