package web

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

const panelBeatKey = "panel.heartbeat"

// beatTolerance is how many beats in a row may fail before the panel says so.
const beatTolerance = 5

type panelBeatSettings struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

// panelBeat calls an outside monitor every minute while the panel works. The
// monitor raises the alarm when the calls stop: a panel that is down cannot.
type panelBeat struct {
	settings interface {
		GetJSON(context.Context, string, any) (bool, error)
		SetJSON(context.Context, string, any) error
	}
	db     *sql.DB
	hub    *alerthub.Hub
	audit  *audit.Service
	client *http.Client

	mu       sync.Mutex
	lastAt   time.Time
	lastOK   time.Time
	problem  string
	failures int
	// alerted is unknown until the first beat settles it.
	alerted *bool
}

func newPanelBeat() *panelBeat {
	return &panelBeat{client: &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{DialContext: netguard.Dialer(10*time.Second, true).DialContext, DisableKeepAlives: true},
		// A monitor answers itself; a redirect is a wrong address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (b *panelBeat) run(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		b.beat(ctx, time.Now())
		cancel()
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}

func (b *panelBeat) load(ctx context.Context) (panelBeatSettings, error) {
	var value panelBeatSettings
	_, err := b.settings.GetJSON(ctx, panelBeatKey, &value)
	return value, err
}

// beat sends one, unless the panel's own database does not answer: a panel
// that cannot work must not look alive.
func (b *panelBeat) beat(ctx context.Context, now time.Time) {
	value, err := b.load(ctx)
	if err != nil {
		return
	}
	if !value.Enabled || value.URL == "" {
		b.mu.Lock()
		b.lastAt, b.lastOK, b.problem, b.failures = time.Time{}, time.Time{}, "", 0
		b.mu.Unlock()
		b.alert(ctx, false, "")
		return
	}
	if b.db != nil && b.db.PingContext(ctx) != nil {
		return
	}
	problem := b.call(ctx, value.URL)
	b.mu.Lock()
	b.lastAt, b.problem = now, problem
	if problem == "" {
		b.lastOK, b.failures = now, 0
	} else {
		b.failures++
	}
	failures := b.failures
	b.mu.Unlock()
	if failures == 0 || failures >= beatTolerance {
		b.alert(ctx, failures > 0, problem)
	}
}

// call returns what went wrong. The address is a secret and stays out of it.
func (b *panelBeat) call(ctx context.Context, address string) string {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "invalid address"
	}
	request.Header.Set("User-Agent", "server-panel-heartbeat")
	response, err := b.client.Do(request)
	if err != nil {
		if inner, ok := err.(*url.Error); ok {
			err = inner.Err
		}
		return err.Error()
	}
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Sprintf("HTTP %d", response.StatusCode)
	}
	return ""
}

func (b *panelBeat) alert(ctx context.Context, failing bool, problem string) {
	b.mu.Lock()
	same := b.alerted != nil && *b.alerted == failing
	b.alerted = &failing
	b.mu.Unlock()
	if same || b.hub == nil {
		return
	}
	b.hub.Fire(ctx, alerthub.Signal{
		Source: "panel", Key: "panel-heartbeat", Level: "warning", NoAI: true, Resolved: !failing,
		Title: "面板的外部心跳发不出去 / The panel's outside heartbeat does not get through",
		Text:  stamped(fmt.Sprintf("连续 %d 次没有送达：%s。外部监控可能会因此误报面板失联。\nIt failed %d times in a row: %s. The outside monitor may report the panel as down.", beatTolerance, problem, beatTolerance, problem)),
	})
}

// ---- API ----

func registerPanelBeatRoutes(group *gin.RouterGroup, b *panelBeat) {
	group.GET(generated.GinPath("settings.heartbeat"), b.get)
	group.PUT(generated.GinPath("settings.heartbeat.update"), b.save)
}

func (b *panelBeat) ready(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return principal, false
	}
	if b.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings are unavailable"})
		return principal, false
	}
	return principal, true
}

func (b *panelBeat) answer(c *gin.Context) {
	value, err := b.load(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "settings could not be read"})
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	stamp := func(at time.Time) string {
		if at.IsZero() {
			return ""
		}
		return at.UTC().Format(time.RFC3339)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": value.Enabled, "url": value.URL, "lastAt": stamp(b.lastAt), "lastOkAt": stamp(b.lastOK), "error": b.problem})
}

func (b *panelBeat) get(c *gin.Context) {
	if _, ok := b.ready(c); ok {
		b.answer(c)
	}
}

// save stores the address and beats at once, so the answer shows whether the
// monitor can be reached.
func (b *panelBeat) save(c *gin.Context) {
	principal, ok := b.ready(c)
	if !ok {
		return
	}
	var input generated.V8PanelHeartbeatInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	value := panelBeatSettings{Enabled: input.Enabled, URL: strings.TrimSpace(input.Url)}
	if value.Enabled && value.URL == "" || value.URL != "" && !validBeatURL(value.URL) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "心跳地址必须是 http 或 https 地址"})
		return
	}
	if err := b.settings.SetJSON(c.Request.Context(), panelBeatKey, value); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "settings could not be saved"})
		return
	}
	message := "outside heartbeat off"
	if value.Enabled {
		message = "outside heartbeat on"
	}
	audit.RecordBestEffort(c.Request.Context(), b.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.heartbeat.update", Target: "panel", Outcome: "success", Message: message})
	b.mu.Lock()
	b.failures = 0
	b.mu.Unlock()
	b.beat(c.Request.Context(), time.Now())
	b.answer(c)
}

func validBeatURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || len(value) > 500 || parsed.User != nil || parsed.Hostname() == "" || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return false
	}
	ip := net.ParseIP(parsed.Hostname())
	return ip == nil || netguard.Allowed(ip, true)
}
