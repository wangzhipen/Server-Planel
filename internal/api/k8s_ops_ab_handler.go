package api

import (
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// RegisterK8sOpsABRoutes registers the Group A & Group B K8s routes:
// KB1 resource right-sizing, KB2 availability audit, KA6 image vulnerability
// scanning, KB3 visual NetworkPolicy builder, KB4 port forwarding, and
// KB5 cross-environment promotion.
func RegisterK8sOpsABRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	// KB1 Right-Sizing
	group.GET(generated.GinPath("k8s.rightsizing.list"), handler.RightSizing)
	group.POST(generated.GinPath("k8s.rightsizing.plan"), handler.PlanRightSizing)
	group.POST(generated.GinPath("k8s.rightsizing.apply"), handler.ApplyRightSizing)
	// KB2 Availability Audit
	group.GET(generated.GinPath("k8s.availability.audit"), handler.AvailabilityAudit)
	group.POST(generated.GinPath("k8s.availability.plan"), handler.PlanAvailabilityFix)
	group.POST(generated.GinPath("k8s.availability.apply"), handler.ApplyAvailabilityFix)
	// KA6 Image Vulnerability Scanning
	group.GET(generated.GinPath("k8s.imagescans.list"), handler.ListImageScans)
	group.POST(generated.GinPath("k8s.imagescans.start"), handler.StartImageScan)
	group.PUT(generated.GinPath("k8s.imagescans.settings"), handler.SaveImageScanSettings)
	// KB3 Visual NetworkPolicy
	group.GET(generated.GinPath("k8s.netpol.overview"), handler.NetworkPolicyOverview)
	group.POST(generated.GinPath("k8s.netpol.plan"), handler.PlanNetworkPolicy)
	group.POST(generated.GinPath("k8s.netpol.apply"), handler.ApplyNetworkPolicy)
	// KB4 Port Forwarding
	group.GET(generated.GinPath("k8s.portforwards.list"), handler.ListPortForwards)
	group.POST(generated.GinPath("k8s.portforwards.start"), handler.StartPortForward)
	group.DELETE(generated.GinPath("k8s.portforwards.stop"), handler.StopPortForward)
	// KB5 Environment Promotion
	group.POST(generated.GinPath("k8s.promote.compare"), handler.ComparePromotion)
	group.POST(generated.GinPath("k8s.promote.plan"), handler.PlanPromotion)
	group.POST(generated.GinPath("k8s.promote.apply"), handler.ApplyPromotion)
}

func (h *K8sHandler) RightSizing(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	report, err := h.service.ResourceRecommendations(c.Request.Context(), actor, c.Param("clusterId"), c.Query("namespace"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *K8sHandler) PlanRightSizing(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRightSizingInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid right-sizing request"})
		return
	}
	plan, objects, err := h.service.PlanRightSizing(c.Request.Context(), actor, c.Param("clusterId"), k8s.RightSizingApplyInput{
		Kind: input.Kind, Namespace: input.Namespace, Name: input.Name, Container: input.Container,
		CPURequest: input.CpuRequest, CPULimit: input.CpuLimit, MemoryRequest: input.MemoryRequest, MemoryLimit: input.MemoryLimit,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan, "objects": objects})
}

func (h *K8sHandler) ApplyRightSizing(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRightSizingInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid right-sizing request"})
		return
	}
	results, err := h.service.ApplyRightSizing(c.Request.Context(), actor, c.Param("clusterId"), k8s.RightSizingApplyInput{
		Kind: input.Kind, Namespace: input.Namespace, Name: input.Name, Container: input.Container,
		CPURequest: input.CpuRequest, CPULimit: input.CpuLimit, MemoryRequest: input.MemoryRequest, MemoryLimit: input.MemoryLimit,
		Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) AvailabilityAudit(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	report, err := h.service.AvailabilityAudit(c.Request.Context(), actor, c.Param("clusterId"), c.Query("namespace"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *K8sHandler) PlanAvailabilityFix(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sAvailabilityFixInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid availability fix request"})
		return
	}
	plan, objects, err := h.service.PlanAvailabilityFix(c.Request.Context(), actor, c.Param("clusterId"), k8s.AvailabilityFixInput{
		Kind: input.Kind, Namespace: input.Namespace, Name: input.Name, FixAction: input.FixAction,
		ProbePort: input.ProbePort, ProbePath: input.ProbePath,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan, "objects": objects})
}

func (h *K8sHandler) ApplyAvailabilityFix(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sAvailabilityFixInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid availability fix request"})
		return
	}
	results, err := h.service.ApplyAvailabilityFix(c.Request.Context(), actor, c.Param("clusterId"), k8s.AvailabilityFixInput{
		Kind: input.Kind, Namespace: input.Namespace, Name: input.Name, FixAction: input.FixAction,
		ProbePort: input.ProbePort, ProbePath: input.ProbePath,
		Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) ListImageScans(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	overview, err := h.service.ListImageScans(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "overview": overview})
}

func (h *K8sHandler) StartImageScan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sImageScanInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid image scan request"})
		return
	}
	scan, err := h.service.StartImageScan(c.Request.Context(), actor, c.Param("clusterId"), k8s.ImageScanInput{Image: input.Image})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "scan": scan})
}

func (h *K8sHandler) SaveImageScanSettings(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sImageScanSettingsInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid image scan settings"})
		return
	}
	saved, err := h.service.SaveImageScanSettings(c.Request.Context(), actor, c.Param("clusterId"), k8s.ImageScanSettings{
		WarnOnCritical: input.WarnOnCritical,
		DailyScan:      input.DailyScan,
		TrivyImage:     input.TrivyImage,
		DBRepository:   input.DbRepository,
		OfflineDB:      input.OfflineDb,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": saved})
}

func (h *K8sHandler) NetworkPolicyOverview(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	overview, err := h.service.NetworkPolicyOverview(c.Request.Context(), actor, c.Param("clusterId"), c.Query("namespace"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "overview": overview})
}

func toStringMap(raw map[string]any) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		if sv, ok := v.(string); ok {
			out[k] = sv
		}
	}
	return out
}

func (h *K8sHandler) PlanNetworkPolicy(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sNetPolInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid network policy request"})
		return
	}
	result, err := h.service.PlanNetworkPolicy(c.Request.Context(), actor, c.Param("clusterId"), k8s.NetPolInput{
		Namespace: input.Namespace, Name: input.Name, Preset: input.Preset,
		PodSelector: toStringMap(input.PodSelector), AllowedNamespaces: input.AllowedNamespaces, Ports: input.Ports,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *K8sHandler) ApplyNetworkPolicy(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sNetPolInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid network policy request"})
		return
	}
	results, err := h.service.ApplyNetworkPolicy(c.Request.Context(), actor, c.Param("clusterId"), k8s.NetPolInput{
		Namespace: input.Namespace, Name: input.Name, Preset: input.Preset,
		PodSelector: toStringMap(input.PodSelector), AllowedNamespaces: input.AllowedNamespaces, Ports: input.Ports,
		Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) ListPortForwards(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	forwards, err := h.service.ListPortForwards(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "forwards": forwards})
}

func (h *K8sHandler) StartPortForward(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sPortForwardInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid port-forward request"})
		return
	}
	forward, err := h.service.StartPortForward(c.Request.Context(), actor, c.Param("clusterId"), k8s.PortForwardInput{
		Namespace: input.Namespace, TargetKind: input.TargetKind, TargetName: input.TargetName,
		TargetPort: input.TargetPort, TTLMinutes: input.TtlMinutes,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "forward": forward})
}

func (h *K8sHandler) StopPortForward(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.StopPortForward(c.Request.Context(), actor, c.Param("clusterId"), strings.TrimSpace(c.Param("forwardId"))); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) ComparePromotion(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sPromotionInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid promotion request"})
		return
	}
	diff, err := h.service.ComparePromotion(c.Request.Context(), actor, k8s.PromotionInput{
		SourceClusterID: input.SourceClusterId, SourceNamespace: input.SourceNamespace,
		TargetClusterID: input.TargetClusterId, TargetNamespace: input.TargetNamespace,
		Kind: input.Kind, SourceName: input.SourceName, TargetName: input.TargetName,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "diff": diff})
}

func (h *K8sHandler) PlanPromotion(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sPromotionInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid promotion request"})
		return
	}
	diff, plan, objects, err := h.service.PlanPromotion(c.Request.Context(), actor, k8s.PromotionInput{
		SourceClusterID: input.SourceClusterId, SourceNamespace: input.SourceNamespace,
		TargetClusterID: input.TargetClusterId, TargetNamespace: input.TargetNamespace,
		Kind: input.Kind, SourceName: input.SourceName, TargetName: input.TargetName,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "diff": diff, "plan": plan, "objects": objects})
}

func (h *K8sHandler) ApplyPromotion(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sPromotionInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid promotion request"})
		return
	}
	results, err := h.service.ApplyPromotion(c.Request.Context(), actor, k8s.PromotionInput{
		SourceClusterID: input.SourceClusterId, SourceNamespace: input.SourceNamespace,
		TargetClusterID: input.TargetClusterId, TargetNamespace: input.TargetNamespace,
		Kind: input.Kind, SourceName: input.SourceName, TargetName: input.TargetName,
		Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}
