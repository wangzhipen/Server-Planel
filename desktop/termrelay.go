//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// A shell belongs to its connection to the panel. Keeping that connection here,
// with the program instead of the page, lets a terminal move to another window
// or survive a page reload with whatever is running in it.
const (
	// How long a shell waits for a page. It also delays the end of a shell whose
	// window was closed, so it has to stay modest.
	relayGrace        = 60 * time.Second
	relayHistoryLimit = 1 << 20
	relayWriteLimit   = 15 * time.Second
)

var relayIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// The page's end of the connection is this program, on the same computer.
var relayUpgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

type relayFrame struct {
	kind int
	data []byte
}

type termRelay struct {
	gateway *Gateway
	id      string
	query   string

	upstream *websocket.Conn
	sendMu   sync.Mutex

	mu      sync.Mutex
	page    *websocket.Conn
	opened  *relayFrame
	history []relayFrame
	size    int
	grace   *time.Timer
	done    bool
}

func relayFrameType(data []byte) string {
	if len(data) > 4096 {
		return ""
	}
	var frame struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(data, &frame)
	return frame.Type
}

func (g *Gateway) serveRelay(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	id := query.Get("relay")
	if !relayIDPattern.MatchString(id) {
		http.Error(writer, "bad terminal id", http.StatusBadRequest)
		return
	}
	query.Del("relay")
	key := query.Encode()

	g.mu.Lock()
	relay := g.relays[id]
	g.mu.Unlock()
	if relay != nil && relay.query != key {
		http.Error(writer, "this terminal belongs to another host", http.StatusConflict)
		return
	}
	if relay == nil {
		upstream, err := g.dialPanel("/ws/v8/terminal?" + key)
		if err != nil {
			g.proxyError(writer, request, err)
			return
		}
		relay = &termRelay{gateway: g, id: id, query: key, upstream: upstream}
		g.mu.Lock()
		if g.relays == nil {
			g.relays = map[string]*termRelay{}
		}
		g.relays[id] = relay
		g.mu.Unlock()
		go relay.readUpstream()
	}
	page, err := relayUpgrader.Upgrade(writer, request, nil)
	if err != nil {
		relay.detach(nil)
		return
	}
	relay.attach(page)
	relay.readPage(page)
}

// dialPanel opens a WebSocket to the panel the way the proxy would forward one.
func (g *Gateway) dialPanel(target string) (*websocket.Conn, error) {
	route := g.route.Load()
	scheme := "ws"
	if route.target.Scheme == "https" {
		scheme = "wss"
	}
	dialer := websocket.Dialer{
		Proxy:            panelProxy,
		NetDialContext:   route.transport.DialContext,
		TLSClientConfig:  route.transport.TLSClientConfig,
		HandshakeTimeout: 20 * time.Second,
	}
	cookies := &http.Request{Header: http.Header{}}
	g.addPanelCookies(cookies)
	header := cookies.Header
	header.Set("Origin", route.url)
	conn, response, err := dialer.Dial(scheme+"://"+route.target.Host+target, header)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	return conn, err
}

// attach gives the shell a page: a later page takes over from an earlier one and
// is first shown what the shell has printed so far.
func (r *termRelay) attach(page *websocket.Conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		_ = page.Close()
		return
	}
	if r.page != nil {
		logf("terminal %s: a new page took over", r.id)
		if r.writePageLocked(relayFrame{websocket.TextMessage, []byte(`{"type":"relay-moved"}`)}) {
			_ = r.page.Close()
		}
	}
	if r.grace != nil {
		r.grace.Stop()
		r.grace = nil
	}
	r.page = page
	if r.opened == nil {
		return
	}
	frames := append([]relayFrame{{websocket.TextMessage, []byte(`{"type":"relay-replay"}`)}, *r.opened}, r.history...)
	for _, frame := range frames {
		if !r.writePageLocked(frame) {
			return
		}
	}
}

func (r *termRelay) writePageLocked(frame relayFrame) bool {
	if r.page == nil {
		return false
	}
	_ = r.page.SetWriteDeadline(time.Now().Add(relayWriteLimit))
	if err := r.page.WriteMessage(frame.kind, frame.data); err != nil {
		logf("terminal %s: page write failed: %v", r.id, err)
		r.detachLocked(r.page)
		return false
	}
	return true
}

// detach starts the wait for another page. A nil page means none ever came.
func (r *termRelay) detach(page *websocket.Conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.detachLocked(page)
}

func (r *termRelay) detachLocked(page *websocket.Conn) {
	if r.done || r.page != page {
		return
	}
	if page != nil {
		_ = page.Close()
	}
	r.page = nil
	if r.grace == nil {
		r.grace = time.AfterFunc(relayGrace, r.expire)
	}
}

func (r *termRelay) expire() {
	r.mu.Lock()
	abandoned := r.page == nil
	r.mu.Unlock()
	if abandoned {
		logf("terminal %s: no page came back, ending the shell", r.id)
		r.finish()
	}
}

// finish ends the shell. Once only: both directions come here when they stop.
func (r *termRelay) finish() {
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		return
	}
	r.done = true
	if r.grace != nil {
		r.grace.Stop()
	}
	page := r.page
	r.page = nil
	r.mu.Unlock()

	r.gateway.mu.Lock()
	if r.gateway.relays[r.id] == r {
		delete(r.gateway.relays, r.id)
	}
	r.gateway.mu.Unlock()
	_ = r.upstream.Close()
	if page != nil {
		_ = page.Close()
	}
}

func (r *termRelay) readUpstream() {
	defer r.finish()
	for {
		kind, data, err := r.upstream.ReadMessage()
		if err != nil {
			logf("terminal %s: panel connection ended: %v", r.id, err)
			return
		}
		frame := relayFrame{kind, data}
		r.mu.Lock()
		switch relayFrameType(data) {
		case "pong":
		case "opened":
			r.opened = &frame
		default:
			r.remember(frame)
		}
		r.writePageLocked(frame)
		r.mu.Unlock()
	}
}

// remember keeps the end of the output, whole frames at a time.
func (r *termRelay) remember(frame relayFrame) {
	r.history = append(r.history, frame)
	r.size += len(frame.data)
	for r.size > relayHistoryLimit && len(r.history) > 1 {
		r.size -= len(r.history[0].data)
		r.history[0] = relayFrame{}
		r.history = r.history[1:]
	}
}

func (r *termRelay) readPage(page *websocket.Conn) {
	for {
		kind, data, err := page.ReadMessage()
		if err != nil {
			logf("terminal %s: page left: %v", r.id, err)
			r.detach(page)
			return
		}
		// The page's way of saying the shell is finished with, not moving.
		if kind == websocket.TextMessage && bytes.Contains(data, []byte("relay-close")) && relayFrameType(data) == "relay-close" {
			r.finish()
			return
		}
		r.sendMu.Lock()
		_ = r.upstream.SetWriteDeadline(time.Now().Add(relayWriteLimit))
		err = r.upstream.WriteMessage(kind, data)
		r.sendMu.Unlock()
		if err != nil {
			logf("terminal %s: panel write failed: %v", r.id, err)
			r.finish()
			return
		}
	}
}

func (g *Gateway) closeRelays() {
	g.mu.Lock()
	relays := make([]*termRelay, 0, len(g.relays))
	for _, relay := range g.relays {
		relays = append(relays, relay)
	}
	g.mu.Unlock()
	for _, relay := range relays {
		relay.finish()
	}
}
