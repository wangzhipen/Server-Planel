package logship

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestPodCollector(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	write := func(rel, text string, appendTo bool) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		if appendTo {
			flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		}
		file, err := os.OpenFile(path, flags, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	write("default_web-1_uid1/app/0.log", "2026-11-18T07:00:00.1Z stdout F started\n2026-11-18T07:00:01Z stderr F ERROR boom\n", false)
	write("other_x_uid2/app/0.log", "2026-11-18T07:00:00Z stdout F not mine\n", false)
	collector := &PodCollector{Namespace: "default", Root: root}
	result, err := collector.Collect(context.Background(), "", now)
	if err != nil || len(result.Events) != 2 {
		t.Fatalf("first: %v %+v", err, result.Events)
	}
	if result.Events[0].Message != "web-1/app: started" || result.Events[1].Severity != "error" || result.Events[0].Time != "2026-11-18T07:00:00.1Z" {
		t.Fatalf("lines: %+v", result.Events)
	}
	// Nothing new, then new lines and a new Pod (read from its start).
	result, _ = collector.Collect(context.Background(), result.Cursor, now)
	if len(result.Events) != 0 {
		t.Fatalf("repeat: %+v", result.Events)
	}
	write("default_web-1_uid1/app/0.log", "2026-11-18T07:01:00Z stdout F again\n", true)
	write("default_web-2_uid3/app/0.log", "2026-11-18T07:01:00Z stdout F hello\n", false)
	result, _ = collector.Collect(context.Background(), result.Cursor, now)
	messages := []string{}
	for _, event := range result.Events {
		messages = append(messages, event.Message)
	}
	if strings.Join(messages, "|") != "web-1/app: again|web-2/app: hello" {
		t.Fatalf("new: %v", messages)
	}
	if !ValidOpsSource(protocol.OpsLogSource{Kind: OpsPod, Target: "default"}, "linux") || ValidOpsSource(protocol.OpsLogSource{Kind: OpsPod, Target: "../etc"}, "linux") || ValidOpsSource(protocol.OpsLogSource{Kind: OpsPod, Target: "default"}, "windows") {
		t.Fatal("pod source validation")
	}
}
