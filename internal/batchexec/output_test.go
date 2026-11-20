package batchexec

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// B3-01: a big output keeps its start and its end and says what was left out.
func TestHeadTailKeepsBothEnds(t *testing.T) {
	var lines []string
	for i := 1; i <= 200000; i++ {
		lines = append(lines, fmt.Sprint(i))
	}
	output := strings.Join(lines, "\n") + "\n"
	kept := outputOf(hostexec.Result{Output: output}, 16*1024)
	if len(kept) > 16*1024 {
		t.Fatalf("kept %d bytes", len(kept))
	}
	if !strings.HasPrefix(kept, "1\n2\n3\n") || !strings.HasSuffix(kept, "199999\n200000\n") || !strings.Contains(kept, "lines (") || !strings.Contains(kept, "已省略") {
		t.Fatalf("head, tail or note missing: %q … %q", kept[:40], kept[len(kept)-40:])
	}
	if short := headTail("small", 100); short != "small" {
		t.Fatalf("short output changed: %q", short)
	}
	if note := outputOf(hostexec.Result{Output: "x", Truncated: true}, 100); !strings.Contains(note, "256 KB") {
		t.Fatalf("host-side truncation not noted: %q", note)
	}
}

// B3-03: an over-long command says the limit and what to do instead.
func TestLongCommandExplainsTheLimit(t *testing.T) {
	service := &Service{Exec: noExec, Hosts: fakeHosts{{ID: "h", Enabled: true}}}
	_, err := service.Start(hosts.User{ID: "u"}, []string{"h"}, strings.Repeat("x", MaxCommand+1), 10, false)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "8001") || strings.HasPrefix(err.Error(), "invalid") {
		t.Fatalf("err=%v", err)
	}
}

func noExec(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error) {
	return hostexec.Result{}, nil
}
