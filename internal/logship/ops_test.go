package logship

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestValidOpsSource(t *testing.T) {
	cases := []struct {
		source   protocol.OpsLogSource
		platform string
		want     bool
	}{
		{protocol.OpsLogSource{Kind: "service", Target: "nginx.service"}, "linux", true},
		{protocol.OpsLogSource{Kind: "service", Target: "nginx; rm -rf /"}, "linux", false},
		{protocol.OpsLogSource{Kind: "service", Target: "nginx"}, "windows", false},
		{protocol.OpsLogSource{Kind: "file", Target: "/var/log/app/app.log"}, "linux", true},
		{protocol.OpsLogSource{Kind: "access", Target: "/www/wwwlogs/site.log"}, "linux", true},
		{protocol.OpsLogSource{Kind: "file", Target: "/etc/shadow"}, "linux", false},
		{protocol.OpsLogSource{Kind: "file", Target: "/var/log/../../etc/passwd.log"}, "linux", false},
		{protocol.OpsLogSource{Kind: "file", Target: "/home/u/.ssh/id_rsa"}, "linux", false},
		{protocol.OpsLogSource{Kind: "file", Target: `C:\inetpub\logs\LogFiles\W3SVC1\u_ex261118.log`}, "windows", true},
		{protocol.OpsLogSource{Kind: "file", Target: `C:\inetpub\..\Windows\x.log`}, "windows", false},
		{protocol.OpsLogSource{Kind: "docker", Target: "web-1"}, "linux", true},
		{protocol.OpsLogSource{Kind: "docker", Target: "-web"}, "linux", false},
		{protocol.OpsLogSource{Kind: "shell", Target: "ls"}, "linux", false},
	}
	for _, item := range cases {
		if got := ValidOpsSource(item.source, item.platform); got != item.want {
			t.Errorf("%s on %s: got %v", item.source.Source(), item.platform, got)
		}
	}
}

func TestParseServiceJournalAndContainerLog(t *testing.T) {
	output := `{"__CURSOR":"c1","MESSAGE":"started","PRIORITY":"6","__REALTIME_TIMESTAMP":"1795000000000000"}
{"__CURSOR":"c2","MESSAGE":"","PRIORITY":"6"}
{"__CURSOR":"c3","MESSAGE":"upstream timed out","PRIORITY":"3","__REALTIME_TIMESTAMP":"1795000001000000"}`
	events, cursor := ParseServiceJournal(output)
	if cursor != "c3" || len(events) != 2 || events[1].Severity != "error" || events[0].Time == "" {
		t.Fatalf("journal %+v %s", events, cursor)
	}
	logs := "2026-11-18T10:00:00.000000001Z first\n2026-11-18T10:00:01.5Z ERROR second\nnot a line\n2026-11-18T10:00:02Z third"
	first := time.Date(2026, 11, 18, 10, 0, 0, 1, time.UTC).UnixNano()
	lines, newest := ParseContainerLog(logs, first)
	if len(lines) != 2 || lines[0].Severity != "error" || newest != time.Date(2026, 11, 18, 10, 0, 2, 0, time.UTC).UnixNano() {
		t.Fatalf("container %+v %d", lines, newest)
	}
	if AccessLevel(`1.2.3.4 - - [18/Nov/2026:10:00:00 +0000] "GET / HTTP/1.1" 502 0 "-" "-"`) != "error" {
		t.Fatal("access 5xx is an error")
	}
}

func TestOpsCollectorsSkipInvalidAndDuplicates(t *testing.T) {
	run := func(context.Context, string, ...string) (string, error) { return "", nil }
	fetch := func(context.Context, string, int64, int64) (string, error) { return "", nil }
	list := OpsCollectors([]protocol.OpsLogSource{
		{Kind: "service", Target: "nginx"}, {Kind: "service", Target: "nginx"}, {Kind: "file", Target: "/etc/shadow"},
		{Kind: "docker", Target: "web"}, {Kind: "access", Target: "/var/log/nginx/access.log"},
	}, "linux", run, fetch)
	names := []string{}
	for _, collector := range list {
		names = append(names, collector.Source())
	}
	if len(names) != 3 || names[0] != "service:nginx" || names[1] != "docker:web" || names[2] != "access:/var/log/nginx/access.log" {
		t.Fatalf("collectors %v", names)
	}
	if got := OpsCollectors([]protocol.OpsLogSource{{Kind: "service", Target: "nginx"}}, "linux", nil, fetch); len(got) != 0 {
		t.Fatal("no journal runner, no service collector")
	}
}

func TestOpsShipperCapsLinesAndStaysQuiet(t *testing.T) {
	big := &fakeCollector{name: "service:app"}
	for i := 0; i < 30; i++ {
		big.events = append(big.events, protocol.LogEvent{Message: "line " + strconv.Itoa(i)})
	}
	panel := &fakePanel{}
	configured := 0
	shipper := &Shipper{Dir: t.TempDir(), Send: panel.send, CycleLimit: 20, Quiet: true, Configure: func() []Collector {
		configured++
		return []Collector{big}
	}}
	if err := shipper.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if configured != 1 || len(panel.events) != 20 || panel.events[19].Seq != 20 {
		t.Fatalf("shipped %d (configured %d)", len(panel.events), configured)
	}
	if panel.sources[0].Dropped != 10 {
		t.Fatalf("dropped %+v", panel.sources)
	}
	for _, event := range panel.events {
		if event.Source != "service:app" {
			t.Fatalf("quiet shipper sent %+v", event)
		}
	}
}

func TestOpsFileCollectorReadsEveryLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(path, []byte("boot ok\nWARN disk 91%\n\nfatal: out of memory\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	collector := &FileCollector{Name: "file:" + path, Paths: []string{path}, Parse: OpsLine(false)}
	result, err := collector.Collect(context.Background(), "", time.Now())
	if err != nil || len(result.Events) != 3 || result.Events[1].Severity != "warning" || result.Events[2].Severity != "error" {
		t.Fatalf("file %+v %v", result.Events, err)
	}
}
