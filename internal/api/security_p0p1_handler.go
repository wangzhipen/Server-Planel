package api

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/gin-gonic/gin"
)

// SecurityP0P1Handler exposes the P0+P1 Security Center capabilities:
// - O5 External Attack Surface Scan
// - Unified K8s Security Posture (CVE scans + external drift + NotReady nodes)
// - Fleet-Wide IP Ban Sync (list / ban / unban across all hosts)
// - Secret & Credential Hygiene Scanner (metadata only, never secret contents)
type SecurityP0P1Handler struct {
	Hosts *hosts.AccessResolver
	Exec  *hostexec.Executor
	K8s   *k8s.Service
}

func RegisterSecurityP0P1Routes(group *gin.RouterGroup, handler *SecurityP0P1Handler) {
	group.POST(generated.GinPath("security.surface.scan"), handler.ExternalSurfaceScan)
	group.GET(generated.GinPath("security.k8s.posture"), handler.K8sPosture)
	group.GET(generated.GinPath("security.fleetban.list"), handler.ListFleetBans)
	group.POST(generated.GinPath("security.fleetban.ban"), handler.CreateFleetBan)
	group.DELETE(generated.GinPath("security.fleetban.unban"), handler.LiftFleetBan)
	group.POST(generated.GinPath("security.secrets.hygiene"), handler.SecretHygiene)
}

func (h *SecurityP0P1Handler) ExternalSurfaceScan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var in generated.V8SecuritySurfaceInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid external surface scan input"})
		return
	}
	report, err := security.ScanExternalSurface(c.Request.Context(), security.ExternalSurfaceInput{
		Target:        in.Target,
		CheckWebPaths: in.CheckWebPaths,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	md := security.BuildSecurityComplianceMarkdown(report.Target, &report, nil)
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report, "markdown": md})
}

func (h *SecurityP0P1Handler) K8sPosture(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	user := hosts.User{ID: actor.ID, Role: actor.Role}
	clustersOut := []gin.H{}
	totalCrit, totalHigh, totalDrift, totalNotReady := 0, 0, 0, 0

	if h != nil && h.K8s != nil {
		if clusters, err := h.K8s.Clusters(c.Request.Context(), user); err == nil {
			for _, cl := range clusters {
				item := gin.H{
					"clusterId":   cl.ID,
					"clusterName": cl.Name,
					"status":      cl.Status,
					"critical":    0,
					"high":        0,
					"drifts":      0,
					"notReady":    0,
				}
				if scans, err := h.K8s.ListImageScans(c.Request.Context(), user, cl.ID); err == nil {
					item["critical"] = scans.CriticalTotal
					item["high"] = scans.HighTotal
					totalCrit += scans.CriticalTotal
					totalHigh += scans.HighTotal
				}
				if drift, err := h.K8s.ExternalChanges(c.Request.Context(), user, cl.ID, ""); err == nil {
					item["drifts"] = drift.HighCount
					totalDrift += drift.HighCount
				}
				if nh, err := h.K8s.NodeHealthLinks(c.Request.Context(), user, cl.ID); err == nil {
					item["notReady"] = nh.NotReadyCount
					totalNotReady += nh.NotReadyCount
				}
				clustersOut = append(clustersOut, item)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"clusters":       clustersOut,
		"criticalCves":   totalCrit,
		"highCves":       totalHigh,
		"externalDrifts": totalDrift,
		"notReadyNodes":  totalNotReady,
	})
}

func (h *SecurityP0P1Handler) ListFleetBans(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "bans": security.ListFleetBans(c.Request.Context())})
}

func (h *SecurityP0P1Handler) CreateFleetBan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var in security.FleetBanInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid fleet ban request"})
		return
	}
	cleanIP, err := security.ValidateBanIP(in.IP)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	cmd, err := security.BuildLinuxBanCommand(cleanIP, false)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	applied, failed := h.dispatchFleetBanCommand(c, hosts.User{ID: actor.ID, Role: actor.Role}, cmd)
	saved, err := security.SaveFleetBan(c.Request.Context(), security.FleetBanRecord{
		IP:           cleanIP,
		Reason:       strings.TrimSpace(in.Reason),
		TTLHours:     in.TTLHours,
		Status:       "active",
		AppliedHosts: applied,
		FailedHosts:  failed,
		CreatedBy:    actor.ID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "ban": saved})
}

func (h *SecurityP0P1Handler) LiftFleetBan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	ip, err := security.MarkFleetBanLifted(c.Request.Context(), c.Param("banId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	if cmd, cmdErr := security.BuildLinuxBanCommand(ip, true); cmdErr == nil {
		h.dispatchFleetBanCommand(c, hosts.User{ID: actor.ID, Role: actor.Role}, cmd)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "fleet ban lifted"})
}

func (h *SecurityP0P1Handler) dispatchFleetBanCommand(c *gin.Context, user hosts.User, cmd string) (applied, failed int) {
	if h == nil || h.Hosts == nil || h.Exec == nil {
		return 0, 0
	}
	list, err := h.Hosts.AccessibleHosts(user)
	if err != nil {
		return 0, 0
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, item := range list {
		if !item.Enabled {
			continue
		}
		hostID := item.ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, runErr := h.Exec.Run(c.Request.Context(), user, hostID, cmd, 15*time.Second)
			mu.Lock()
			defer mu.Unlock()
			if runErr == nil && res.ExitCode == 0 {
				applied++
			} else {
				failed++
			}
		}()
	}
	wg.Wait()
	return applied, failed
}

func (h *SecurityP0P1Handler) SecretHygiene(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Exec == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host executor unavailable"})
		return
	}
	hostID := c.Param("hostId")
	res, err := h.Exec.Run(c.Request.Context(), hosts.User{ID: actor.ID, Role: actor.Role}, hostID, security.BuildSecretHygieneCommand(), 20*time.Second)
	if err != nil {
		// A host the user may not reach (or that does not exist) is a 403,
		// an offline agent a 503; only a failure on the host is a 502.
		if errors.Is(err, hosts.ErrDenied) || errors.Is(err, hosts.ErrHostNotFound) || agentOffline(err) {
			writeServiceError(c, err)
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	report := security.ParseSecretHygieneOutput(hostID, res.Output)
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}
