//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Forward maps a port on this computer (127.0.0.1 only) to a port on, or
// reachable from, a managed host, through the panel. Local tools such as a
// database client then connect to the host's service as if it were here.
type Forward struct {
	ID        string `json:"id"`
	Panel     string `json:"panel"`
	HostID    string `json:"hostId"`
	HostName  string `json:"hostName,omitempty"`
	Name      string `json:"name,omitempty"`
	Target    string `json:"target,omitempty"` // empty: the host itself
	Port      int    `json:"port"`
	LocalPort int    `json:"localPort"`
	Enabled   bool   `json:"enabled"`
}

// forwardRun is one forward that is listening.
type forwardRun struct {
	listener  net.Listener
	active    atomic.Int32
	total     atomic.Int64
	latencyMs atomic.Int64
	mu        sync.Mutex
	err       string
	conns     map[net.Conn]struct{}
}

func (r *forwardRun) setError(text string) {
	r.mu.Lock()
	r.err = text
	r.mu.Unlock()
	ui(func() {
		if app != nil {
			app.broadcastState()
		}
	})
}

var (
	forwardTargetPattern = regexp.MustCompile(`^[0-9A-Fa-f.:\[\]]{0,45}$`)
	forwardIDPattern     = regexp.MustCompile(`^[A-Za-z0-9-]{1,40}$`)
	forwardMu            sync.Mutex
	forwardRuns          = map[string]*forwardRun{}
	forwardSeq           atomic.Int64
)

// validForward checks a forward from the page; the panel checks the target
// again before it dials anything.
func validForward(item Forward) error {
	switch {
	case !forwardIDPattern.MatchString(item.ID):
		return errors.New("id")
	case strings.TrimSpace(item.HostID) == "" || len(item.HostID) > 128:
		return errors.New("host")
	case item.Port < 1 || item.Port > 65535:
		return errors.New("port")
	case item.LocalPort != 0 && (item.LocalPort < 1024 || item.LocalPort > 65535):
		return errors.New("local port")
	case !forwardTargetPattern.MatchString(item.Target):
		return errors.New("target")
	case len(item.Name) > 80 || len(item.HostName) > 128:
		return errors.New("name")
	}
	return nil
}

// forwardsState is what the page shows: every forward of the panel with
// whether it listens, its connections and the last problem.
func (a *App) forwardsState(panel string) []map[string]any {
	list := []map[string]any{}
	forwardMu.Lock()
	defer forwardMu.Unlock()
	for _, item := range a.config.Forwards {
		if item.Panel != panel {
			continue
		}
		entry := map[string]any{"id": item.ID, "hostId": item.HostID, "hostName": item.HostName, "name": item.Name, "target": item.Target, "port": item.Port, "localPort": item.LocalPort, "enabled": item.Enabled, "listening": false, "active": 0, "total": 0, "latencyMs": int64(0), "error": ""}
		if run := forwardRuns[item.ID]; run != nil {
			run.mu.Lock()
			entry["error"] = run.err
			run.mu.Unlock()
			entry["listening"] = run.listener != nil
			entry["active"] = run.active.Load()
			entry["total"] = run.total.Load()
			entry["latencyMs"] = run.latencyMs.Load()
			if run.listener != nil {
				entry["localPort"] = run.listener.Addr().(*net.TCPAddr).Port
			}
		}
		list = append(list, entry)
	}
	return list
}

// startForwards opens the enabled forwards; called once the client is up.
func (a *App) startForwards() {
	for _, item := range a.config.Forwards {
		if item.Enabled {
			a.openForward(item)
		}
	}
}

func (a *App) openForward(item Forward) {
	a.closeForward(item.ID)
	run := &forwardRun{conns: map[net.Conn]struct{}{}}
	forwardMu.Lock()
	forwardRuns[item.ID] = run
	forwardMu.Unlock()
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(item.LocalPort)))
	if err != nil {
		run.mu.Lock()
		run.err = a.t("本机端口 "+strconv.Itoa(item.LocalPort)+" 已被占用或不可用", "Local port "+strconv.Itoa(item.LocalPort)+" is in use or unavailable")
		run.mu.Unlock()
		logf("forward %s: %v", item.ID, err)
		return
	}
	forwardMu.Lock()
	run.listener = listener
	forwardMu.Unlock()
	// A forward that picked a free port keeps it, so tools keep working.
	if item.LocalPort == 0 {
		port := listener.Addr().(*net.TCPAddr).Port
		for index := range a.config.Forwards {
			if a.config.Forwards[index].ID == item.ID {
				a.config.Forwards[index].LocalPort = port
			}
		}
		a.config.save()
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go a.serveForward(item, run, conn)
		}
	}()
}

func (a *App) closeForward(id string) {
	forwardMu.Lock()
	run := forwardRuns[id]
	delete(forwardRuns, id)
	forwardMu.Unlock()
	if run == nil {
		return
	}
	if run.listener != nil {
		_ = run.listener.Close()
	}
	run.mu.Lock()
	for conn := range run.conns {
		_ = conn.Close()
	}
	run.mu.Unlock()
}

// forwardGateway is the panel's running gateway, looked up on the window
// thread where the client keeps them.
func forwardGateway(panelID string) *Gateway {
	result := make(chan *Gateway, 1)
	ui(func() {
		var gateway *Gateway
		if app != nil {
			if panel := app.config.panel(panelID); panel != nil {
				gateway, _ = app.gatewayFor(panel)
			}
		}
		result <- gateway
	})
	select {
	case gateway := <-result:
		return gateway
	case <-time.After(10 * time.Second):
		return nil
	}
}

func (a *App) serveForward(item Forward, run *forwardRun, conn net.Conn) {
	run.mu.Lock()
	run.conns[conn] = struct{}{}
	run.mu.Unlock()
	run.active.Add(1)
	run.total.Add(1)
	ui(a.broadcastState)
	defer func() {
		_ = conn.Close()
		run.mu.Lock()
		delete(run.conns, conn)
		run.mu.Unlock()
		run.active.Add(-1)
		ui(a.broadcastState)
	}()
	gateway := forwardGateway(item.Panel)
	if gateway == nil {
		run.setError(a.t("面板未连接", "The panel is not connected"))
		return
	}
	query := "hostId=" + url.QueryEscape(item.HostID) + "&port=" + strconv.Itoa(item.Port)
	if item.Target != "" {
		query += "&target=" + url.QueryEscape(item.Target)
	}
	dialStarted := time.Now()
	ws, err := gateway.dialPanel("/ws/v8/forward?" + query)
	if err != nil {
		logf("forward %s: %v", item.ID, err)
		run.setError(a.t("连不上面板（可能需要重新登录，或账号不是管理员）", "Could not reach the panel (you may need to sign in again, or the account is not an administrator)"))
		return
	}
	defer ws.Close()
	// The panel answers with ready, or with why it could not reach the target.
	_ = ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	kind, data, err := ws.ReadMessage()
	if err != nil || kind != websocket.TextMessage {
		run.setError(a.t("面板没有回应", "The panel did not answer"))
		return
	}
	var hello struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &hello)
	if hello.Type != "ready" {
		run.setError(fmt.Sprintf("%s: %s", a.t("连不上目标端口", "Could not reach the target port"), hello.Message))
		return
	}
	_ = ws.SetReadDeadline(time.Time{})
	rtt := time.Since(dialStarted).Milliseconds()
	if rtt < 1 {
		rtt = 1
	}
	run.latencyMs.Store(rtt)
	run.setError("")
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = conn.Close()
			_ = ws.Close()
		})
	}
	go func() {
		defer stop()
		buffer := make([]byte, 32<<10)
		for {
			count, err := conn.Read(buffer)
			if count > 0 {
				_ = ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
				if ws.WriteMessage(websocket.BinaryMessage, buffer[:count]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	defer stop()
	for {
		kind, reader, err := ws.NextReader()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		if _, err := io.Copy(conn, reader); err != nil {
			return
		}
	}
}

// saveForward adds or replaces a forward of this window's panel and opens or
// closes it to match.
func (a *App) saveForward(panel string, item Forward) bool {
	item.Panel = panel
	item.Name, item.HostName, item.Target = strings.TrimSpace(item.Name), strings.TrimSpace(item.HostName), strings.TrimSpace(item.Target)
	if item.ID == "" {
		item.ID = fmt.Sprintf("f%d-%d", time.Now().UnixNano(), forwardSeq.Add(1))
	}
	if validForward(item) != nil {
		return false
	}
	replaced := false
	for index := range a.config.Forwards {
		if a.config.Forwards[index].ID == item.ID {
			if a.config.Forwards[index].Panel != panel {
				return false
			}
			a.config.Forwards[index] = item
			replaced = true
		}
	}
	if !replaced {
		if len(a.config.Forwards) >= 50 {
			return false
		}
		a.config.Forwards = append(a.config.Forwards, item)
	}
	a.config.save()
	if item.Enabled {
		a.openForward(item)
	} else {
		a.closeForward(item.ID)
	}
	a.broadcastState()
	return true
}

func (a *App) deleteForward(panel, id string) {
	kept := a.config.Forwards[:0]
	for _, item := range a.config.Forwards {
		if item.ID == id && item.Panel == panel {
			a.closeForward(id)
			continue
		}
		kept = append(kept, item)
	}
	a.config.Forwards = kept
	a.config.save()
	a.broadcastState()
}

func (a *App) toggleForward(panel, id string, on bool) {
	for index := range a.config.Forwards {
		item := &a.config.Forwards[index]
		if item.ID != id || item.Panel != panel {
			continue
		}
		item.Enabled = on
		a.config.save()
		if on {
			a.openForward(*item)
		} else {
			a.closeForward(id)
		}
	}
	a.broadcastState()
}

// rdpFileText is a Remote Desktop connection file for address, using every
// monitor and sharing this computer's drives when asked.
func rdpFileText(address string, multimon, drives bool) string {
	lines := []string{"full address:s:" + address, "prompt for credentials:i:1", "screen mode id:i:2"}
	if multimon {
		lines = append(lines, "use multimon:i:1")
	}
	if drives {
		lines = append(lines, "drivestoredirect:s:*", "redirectdrives:i:1")
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

func writeRDPFile(address string, multimon, drives bool) (string, error) {
	if !mstscTarget.MatchString(address) {
		return "", errors.New("address")
	}
	name := strings.NewReplacer(":", "_", "[", "", "]", "").Replace(address)
	path := filepath.Join(dataDir(), "rdp", name+".rdp")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, []byte(rdpFileText(address, multimon, drives)), 0o600)
}
