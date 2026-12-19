package k8s

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// hostScript is a fake host executor for task tests: each rule answers the
// scripts sent to one host (or any host, "") that contain a piece of text.
// The first matching rule wins; every call is recorded.
type hostScript struct {
	mu    sync.Mutex
	rules []hostRule
	calls []hostCall
}

type hostRule struct {
	host, contains, output string
	err                    error
}

type hostCall struct{ host, script string }

func (h *hostScript) on(host, contains, output string) *hostScript {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rules = append(h.rules, hostRule{host: host, contains: contains, output: output})
	return h
}

func (h *hostScript) fail(host, contains string) *hostScript {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rules = append(h.rules, hostRule{host: host, contains: contains, err: errors.New("agent offline")})
	return h
}

func (h *hostScript) Run(_ context.Context, _ hosts.User, hostID, script string, _ time.Duration) (hostexec.Result, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, hostCall{host: hostID, script: script})
	for _, rule := range h.rules {
		if (rule.host == "" || rule.host == hostID) && strings.Contains(script, rule.contains) {
			return hostexec.Result{Output: rule.output}, rule.err
		}
	}
	return hostexec.Result{}, nil
}

// sent lists the scripts sent to host that contain text.
func (h *hostScript) sent(host, text string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []string{}
	for _, call := range h.calls {
		if (host == "" || call.host == host) && strings.Contains(call.script, text) {
			out = append(out, call.script)
		}
	}
	return out
}

// nodeLines is listNodes' output for the nodes given as name:status:roles:ip.
func nodeLines(nodes ...string) string {
	lines := []string{}
	for _, node := range nodes {
		parts := strings.Split(node, ":")
		lines = append(lines, "@@NODE "+parts[0]+" "+parts[1]+" "+parts[2]+" 5d v1.34.2+k3s1 "+parts[3]+" <none> Ubuntu 6.8.0 containerd://1.7")
	}
	return strings.Join(lines, "\n")
}
