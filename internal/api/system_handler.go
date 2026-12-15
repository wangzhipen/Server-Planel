package api

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/cloudsync"
	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

// SystemHandler serves the System, AI, notification-channel and
// import/export settings.
type SystemHandler struct {
	settings *settings.Service
	auth     *auth.Service
	ai       *ai.Service
	channels *notification.Channels
	portMap  *portmap.Service
	audit    *audit.Service
	runtime  func() map[string]any
	client   *http.Client
	// Digest manages the zero-token scheduled operational brief.
	Digest *notification.DigestService
	// CloudSync manages read-only multi-cloud instance/DNS sync and expiry backfill.
	CloudSync    *cloudsync.Store
	CloudHosts   func() []hosts.Host
	HostProfiles *hostprofile.Store
	// ClientAddress resolves the caller's address (trusted-proxy aware).
	ClientAddress func(*http.Request) string
	// LicenseKeys replaces the built-in licence keys (tests).
	LicenseKeys []ed25519.PublicKey
}

func NewSystemHandler(settingsService *settings.Service, authService *auth.Service, aiService *ai.Service, channels *notification.Channels, portMap *portmap.Service, auditService *audit.Service, runtime func() map[string]any) *SystemHandler {
	safeClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext:           netguard.Dialer(10*time.Second, false).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &SystemHandler{settings: settingsService, auth: authService, ai: aiService, channels: channels, portMap: portMap, audit: auditService, runtime: runtime, client: safeClient}
}

func RegisterSystemRoutes(group *gin.RouterGroup, h *SystemHandler) {
	group.GET(generated.GinPath("settings.system"), h.System)
	group.PUT(generated.GinPath("settings.system.update"), h.SaveSystem)
	group.POST(generated.GinPath("settings.system.update-check"), h.UpdateCheck)
	group.GET(generated.GinPath("settings.license"), h.License)
	group.PUT(generated.GinPath("settings.license.install"), h.SaveLicense)
	group.DELETE(generated.GinPath("settings.license.remove"), h.DeleteLicense)
	group.GET(generated.GinPath("settings.system.login"), h.LoginPage)
	group.PUT(generated.GinPath("settings.system.login.update"), h.SaveLoginPage)
	group.GET(generated.GinPath("settings.ai"), h.AI)
	group.PUT(generated.GinPath("settings.ai.update"), h.SaveAI)
	group.GET(generated.GinPath("settings.modules"), h.Modules)
	group.PUT(generated.GinPath("settings.modules.update"), h.SaveModules)
	group.GET(generated.GinPath("settings.export"), h.Export)
	group.POST(generated.GinPath("settings.import"), h.Import)
	group.GET(generated.GinPath("notifications.channels"), h.Channels)
	group.PUT(generated.GinPath("notifications.channels.update"), h.SaveChannels)
	group.POST(generated.GinPath("notifications.channels.test"), h.TestChannel)
	group.GET(generated.GinPath("notifications.push.key"), h.PushKey)
	group.POST(generated.GinPath("notifications.push.devices.add"), h.AddPushDevice)
	group.POST(generated.GinPath("notifications.push.devices.remove"), h.RemovePushDevice)
	group.GET(generated.GinPath("notifications.deliveries"), h.Deliveries)
	group.POST(generated.GinPath("notifications.deliveries.resend"), h.ResendDelivery)
	group.GET(generated.GinPath("notifications.digest"), h.GetDigest)
	group.PUT(generated.GinPath("notifications.digest.update"), h.SaveDigest)
	group.POST(generated.GinPath("notifications.digest.send"), h.SendDigest)
	group.GET(generated.GinPath("system.cloudsync.accounts"), h.CloudSyncAccounts)
	group.POST(generated.GinPath("system.cloudsync.account.save"), h.SaveCloudSyncAccount)
	group.DELETE(generated.GinPath("system.cloudsync.account.delete"), h.DeleteCloudSyncAccount)
	group.POST(generated.GinPath("system.cloudsync.account.sync"), h.RunCloudSyncAccount)
}

func (h *SystemHandler) principal(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *SystemHandler) record(c *gin.Context, p server.Principal, action, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: p.ID, Username: p.Username, Role: p.Role, Action: action, Target: "settings", Outcome: "success", Message: message})
}

func writeSettingsError(c *gin.Context, err error) {
	attachCause(c, err)
	switch {
	case errors.Is(err, settings.ErrInvalid), errors.Is(err, notification.ErrInvalid), errors.Is(err, auth.ErrInvalidUserInput):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	default:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "settings operation failed"})
	}
}

func (h *SystemHandler) runtimeInfo() map[string]any {
	info := map[string]any{}
	if h.runtime != nil {
		info = h.runtime()
	}
	if h.portMap != nil {
		low, high := h.portMap.PortRange()
		info["portRange"] = gin.H{"min": low, "max": high}
		info["portMapListenHost"] = h.portMap.BindHost
	}
	return info
}

// ApplySystem pushes saved system settings into running services.
func (h *SystemHandler) ApplySystem(value settings.System) {
	if h.portMap != nil && value.PortRangeMin > 0 && value.PortRangeMax >= value.PortRangeMin {
		h.portMap.SetPortRange(value.PortRangeMin, value.PortRangeMax)
	}
}

func (h *SystemHandler) System(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	value, err := h.settings.SystemSettings(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "system": value, "runtime": h.runtimeInfo()})
}

func (h *SystemHandler) SaveSystem(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		System settings.System `json:"system"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid system settings"})
		return
	}
	value, err := h.settings.SaveSystemSettings(c.Request.Context(), input.System)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	h.ApplySystem(value)
	h.record(c, p, "settings.system.update", "system settings saved")
	c.JSON(http.StatusOK, gin.H{"success": true, "system": value, "runtime": h.runtimeInfo()})
}

// LoginPage returns what the sign-in page shows besides the form.
func (h *SystemHandler) LoginPage(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	value, err := h.settings.LoginPageSettings(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "login": value})
}

func (h *SystemHandler) SaveLoginPage(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		Login settings.LoginPage `json:"login"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid sign-in page settings"})
		return
	}
	value, err := h.settings.SaveLoginPageSettings(c.Request.Context(), input.Login)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "settings.system.login.update", "sign-in page settings saved")
	c.JSON(http.StatusOK, gin.H{"success": true, "login": value})
}

// UpdateCheck reads the configured update manifest: JSON with version and
// optional notes/url/publishedAt.
func (h *SystemHandler) UpdateCheck(c *gin.Context) {
	if _, ok := h.principal(c); !ok {
		return
	}
	value, err := h.settings.SystemSettings(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	current, _ := h.runtimeInfo()["version"].(string)
	result := gin.H{"current": current, "checkedAt": time.Now().UTC().Format(time.RFC3339)}
	if value.UpdateManifestURL == "" {
		result["status"] = "unconfigured"
		c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
		return
	}
	request, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, value.UpdateManifestURL, nil)
	if err != nil {
		writeSettingsError(c, settings.ErrInvalid)
		return
	}
	response, err := h.client.Do(request)
	if err != nil {
		result["status"], result["error"] = "unreachable", "could not reach the update source"
		c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
		return
	}
	defer response.Body.Close()
	var manifest struct {
		Version     string `json:"version"`
		Notes       string `json:"notes"`
		URL         string `json:"url"`
		PublishedAt string `json:"publishedAt"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&manifest) != nil || manifest.Version == "" {
		result["status"], result["error"] = "invalid", "the update source did not return a valid manifest"
		c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
		return
	}
	result["latest"], result["notes"], result["url"], result["publishedAt"] = manifest.Version, manifest.Notes, manifest.URL, manifest.PublishedAt
	if strings.TrimPrefix(manifest.Version, "v") == strings.TrimPrefix(current, "v") {
		result["status"] = "current"
	} else {
		result["status"] = "available"
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *SystemHandler) AI(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	value, err := h.settings.AISettings(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	if value.ToolRounds == 0 {
		value.ToolRounds = ai.ToolRounds()
	}
	usage := []ai.UsageBreakdown{}
	if p.Role == auth.RoleAdmin && h.ai != nil {
		if items, err := h.ai.UsageBreakdown(c.Request.Context(), time.Now().Add(-30*24*time.Hour)); err == nil {
			usage = items
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "ai": value, "usage": usage})
}

// DefaultModelChanged is told when an admin picks a new default model
// (the panel starts an evaluation run of it).
var DefaultModelChanged func(userID, providerID, model string)

func (h *SystemHandler) SaveAI(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		AI settings.AI `json:"ai"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid AI settings"})
		return
	}
	before, _ := h.settings.AISettings(c.Request.Context())
	value, err := h.settings.SaveAISettings(c.Request.Context(), input.AI)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	// A new default model is checked with the evaluation set at once, so a
	// worse model shows up before it answers many questions.
	if DefaultModelChanged != nil && value.DefaultProviderID != "" && (value.DefaultProviderID != before.DefaultProviderID || value.DefaultModel != before.DefaultModel) {
		DefaultModelChanged(p.ID, value.DefaultProviderID, value.DefaultModel)
	}
	ai.SetToolRounds(value.ToolRounds)
	ai.SetMaxRuns(value.MaxRuns)
	ApplyAIPermissions(value)
	ai.SetLightModel(value.LightProviderID, value.LightModel)
	ai.SetLightChat(value.LightChat)
	ai.SetAgentModel(value.AgentProviderID, value.AgentModel)
	ai.SetDefaultModel(value.DefaultProviderID, value.DefaultModel)
	h.record(c, p, "settings.ai.update", "assistant settings saved")
	c.JSON(http.StatusOK, gin.H{"success": true, "ai": value, "usage": []ai.UsageBreakdown{}})
}

// Modules answers which heavy modules the interface shows. Every signed-in
// account reads it, since everyone's navigation depends on it.
func (h *SystemHandler) Modules(c *gin.Context) {
	if _, ok := server.CurrentPrincipal(c); !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings unavailable"})
		return
	}
	value, err := h.settings.Modules(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "modules": value})
}

// SaveModules turns modules on or off for the whole panel (admin only).
func (h *SystemHandler) SaveModules(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		Modules *settings.Modules `json:"modules"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Modules == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid module settings"})
		return
	}
	value, err := h.settings.SaveModules(c.Request.Context(), *input.Modules)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "settings.modules.update", fmt.Sprintf("modules shown: k8s=%t vmlab=%t mcp=%t plugins=%t sso=%t auditKeep=%t", value.K8s, value.VMLab, value.MCP, value.Plugins, value.SSO, value.AuditKeep))
	c.JSON(http.StatusOK, gin.H{"success": true, "modules": value})
}

func (h *SystemHandler) Export(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	version, _ := h.runtimeInfo()["version"].(string)
	document, err := h.settings.ExportAll(c.Request.Context(), version)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "settings.export", "settings exported")
	c.JSON(http.StatusOK, gin.H{"success": true, "document": document})
}

func (h *SystemHandler) Import(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok {
		return
	}
	var input struct {
		Document        settings.Export `json:"document"`
		IncludeSecurity bool            `json:"includeSecurity"`
		DryRun          bool            `json:"dryRun"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid settings document"})
		return
	}
	if input.IncludeSecurity && h.ClientAddress != nil && !input.Document.Security.Normalize().AddressAllowed(h.ClientAddress(c.Request)) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the imported allowlist does not include your current address"})
		return
	}
	applied, err := h.settings.ImportAll(c.Request.Context(), input.Document, input.IncludeSecurity, input.DryRun)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	if !input.DryRun {
		h.ApplySystem(input.Document.System)
		ai.SetToolRounds(input.Document.AI.ToolRounds)
		ai.SetMaxRuns(input.Document.AI.MaxRuns)
		ApplyAIPermissions(input.Document.AI)
		ai.SetLightModel(input.Document.AI.LightProviderID, input.Document.AI.LightModel)
		ai.SetLightChat(input.Document.AI.LightChat)
		ai.SetAgentModel(input.Document.AI.AgentProviderID, input.Document.AI.AgentModel)
		ai.SetDefaultModel(input.Document.AI.DefaultProviderID, input.Document.AI.DefaultModel)
		if h.auth != nil {
			h.auth.InvalidatePolicy()
		}
		h.record(c, p, "settings.import", "settings imported: "+strings.Join(applied, ","))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "applied": applied})
}

func (h *SystemHandler) channelsReady(c *gin.Context) bool {
	if h.channels == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification channels unavailable"})
		return false
	}
	return true
}

func (h *SystemHandler) Channels(c *gin.Context) {
	if _, ok := h.principal(c); !ok || !h.channelsReady(c) {
		return
	}
	items, err := h.channels.List(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "channels": items, "events": notification.EventKinds})
}

func (h *SystemHandler) SaveChannels(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.channelsReady(c) {
		return
	}
	var input struct {
		Channels []notification.Channel `json:"channels"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid channels"})
		return
	}
	items, err := h.channels.Replace(c.Request.Context(), input.Channels)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "notifications.channels.update", "notification channels saved")
	c.JSON(http.StatusOK, gin.H{"success": true, "channels": items, "events": notification.EventKinds})
}

func (h *SystemHandler) TestChannel(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.channelsReady(c) {
		return
	}
	var input generated.V8NotifyChannelTest
	if err := c.ShouldBindJSON(&input); err != nil || input.ChannelId == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "channelId required"})
		return
	}
	if err := h.channels.Test(c.Request.Context(), input.ChannelId); err != nil {
		if errors.Is(err, notification.ErrInvalid) {
			writeSettingsError(c, err)
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	h.record(c, p, "notifications.channels.test", input.ChannelId)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// PushKey is the key a browser subscribes to push messages with.
func (h *SystemHandler) PushKey(c *gin.Context) {
	if _, ok := h.principal(c); !ok || !h.channelsReady(c) {
		return
	}
	key, err := h.channels.PushPublicKey(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "publicKey": key})
}

// AddPushDevice keeps this browser's push subscription as a channel.
func (h *SystemHandler) AddPushDevice(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.channelsReady(c) {
		return
	}
	var input generated.V8NotifyPushDeviceInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid push subscription"})
		return
	}
	device := notification.PushDevice{Name: input.Name, Endpoint: input.Endpoint, P256DH: input.P256dh, Auth: input.Auth, Events: input.Events}
	channel, err := h.channels.AddPushDevice(c.Request.Context(), device)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "notifications.push.add", channel.Name)
	c.JSON(http.StatusOK, gin.H{"success": true, "channel": channel})
}

// RemovePushDevice drops the channel of a browser that turned push off.
func (h *SystemHandler) RemovePushDevice(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.channelsReady(c) {
		return
	}
	var input generated.V8NotifyPushDeviceRemove
	if err := c.ShouldBindJSON(&input); err != nil || input.Endpoint == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "endpoint required"})
		return
	}
	if err := h.channels.RemovePushDevice(c.Request.Context(), input.Endpoint); err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "notifications.push.remove", "push device removed")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Deliveries is the notification delivery log, newest first.
func (h *SystemHandler) Deliveries(c *gin.Context) {
	if _, ok := h.principal(c); !ok || !h.channelsReady(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "deliveries": h.channels.Deliveries(c.Request.Context())})
}

// ResendDelivery queues a failed message again for its channel.
func (h *SystemHandler) ResendDelivery(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.channelsReady(c) {
		return
	}
	id := c.Param("deliveryId")
	if err := h.channels.Resend(c.Request.Context(), id); err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "notifications.deliveries.resend", id)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SystemHandler) digestReady(c *gin.Context) bool {
	if h == nil || h.Digest == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "digest service unavailable"})
		return false
	}
	return true
}

// GetDigest returns the zero-token scheduled ops digest settings and a live preview snapshot.
func (h *SystemHandler) GetDigest(c *gin.Context) {
	if _, ok := h.principal(c); !ok || !h.digestReady(c) {
		return
	}
	cfg, err := h.Digest.Settings(c.Request.Context())
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	snap := h.Digest.BuildSnapshot(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": cfg, "snapshot": snap})
}

// SaveDigest updates the scheduled ops digest settings.
func (h *SystemHandler) SaveDigest(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.digestReady(c) {
		return
	}
	var input notification.DigestSettings
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid digest settings"})
		return
	}
	saved, err := h.Digest.SaveSettings(c.Request.Context(), input)
	if err != nil {
		writeSettingsError(c, err)
		return
	}
	h.record(c, p, "notifications.digest.update", saved.Schedule)
	snap := h.Digest.BuildSnapshot(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": saved, "snapshot": snap})
}

// SendDigest dispatches the ops digest immediately through the configured channels.
func (h *SystemHandler) SendDigest(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.digestReady(c) {
		return
	}
	snap, err := h.Digest.SendNow(c.Request.Context())
	cfg, _ := h.Digest.Settings(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "settings": cfg, "snapshot": snap, "message": err.Error()})
		return
	}
	h.record(c, p, "notifications.digest.send", snap.Title)
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": cfg, "snapshot": snap})
}

func (h *SystemHandler) cloudSyncReady(c *gin.Context) bool {
	if h == nil || h.CloudSync == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "cloud sync unavailable"})
		return false
	}
	return true
}

func (h *SystemHandler) CloudSyncAccounts(c *gin.Context) {
	if _, ok := h.principal(c); !ok || !h.cloudSyncReady(c) {
		return
	}
	items, err := h.CloudSync.List(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to load cloud accounts"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "accounts": items})
}

func (h *SystemHandler) SaveCloudSyncAccount(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.cloudSyncReady(c) {
		return
	}
	var input generated.V8CloudSyncAccountInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid cloud account payload"})
		return
	}
	acc, err := h.CloudSync.Save(c.Request.Context(), cloudsync.AccountInput{
		ID:           input.ID,
		Name:         input.Name,
		Provider:     input.Provider,
		Region:       input.Region,
		AccessKeyID:  input.AccessKeyId,
		AccessSecret: input.AccessSecret,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, cloudsync.ErrNoSealer) {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	h.record(c, p, "system.cloudsync.save", acc.Provider+":"+acc.Name)
	c.JSON(http.StatusOK, gin.H{"success": true, "account": acc})
}

func (h *SystemHandler) DeleteCloudSyncAccount(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.cloudSyncReady(c) {
		return
	}
	id := strings.TrimSpace(c.Param("accountId"))
	if err := h.CloudSync.Delete(c.Request.Context(), id); err != nil {
		if errors.Is(err, cloudsync.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "cloud account not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to delete cloud account"})
		return
	}
	h.record(c, p, "system.cloudsync.delete", id)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SystemHandler) RunCloudSyncAccount(c *gin.Context) {
	p, ok := h.principal(c)
	if !ok || !h.cloudSyncReady(c) {
		return
	}
	id := strings.TrimSpace(c.Param("accountId"))
	var panelHosts []hosts.Host
	if h.CloudHosts != nil {
		panelHosts = h.CloudHosts()
	}
	res, err := h.CloudSync.SyncAccount(c.Request.Context(), id, panelHosts, h.HostProfiles, cloudsync.ClientOptions{})
	if err != nil {
		if errors.Is(err, cloudsync.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "cloud account not found"})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	h.record(c, p, "system.cloudsync.sync", fmt.Sprintf("%s:%d/%d", res.Provider, len(res.Instances), len(res.DNSRecords)))
	c.JSON(http.StatusOK, gin.H{"success": true, "result": res})
}

// ApplyAIPermissions puts the assistant's permission settings (DA6) in force.
func ApplyAIPermissions(value settings.AI) {
	ai.SetAutoModeDisabled(value.DisableAutoMode)
	lines := make([]ai.SystemRuleLine, 0, len(value.PermissionRules))
	for _, rule := range value.PermissionRules {
		lines = append(lines, ai.SystemRuleLine{Rule: rule.Rule, Action: rule.Action})
	}
	ai.SetSystemRules(lines)
}
