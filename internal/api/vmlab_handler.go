package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"io"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gin-gonic/gin"
)

type VMLabHandler struct{ service *vmlab.Service }

func NewVMLabHandler(service *vmlab.Service) *VMLabHandler {
	return &VMLabHandler{service: service}
}

func RegisterVMLabRoutes(group *gin.RouterGroup, handler *VMLabHandler) {
	group.GET(generated.GinPath("vmlab.images"), handler.Images)
	group.POST(generated.GinPath("vmlab.image.download"), handler.DownloadImage)
	group.GET(generated.GinPath("vmlab.capacity"), handler.Capacity)
	group.GET(generated.GinPath("vmlab.networks"), handler.Networks)
	group.POST(generated.GinPath("vmlab.network.create"), handler.CreateNetwork)
	group.GET(generated.GinPath("vmlab.instances"), handler.Instances)
	group.POST(generated.GinPath("vmlab.instance.create"), handler.CreateInstance)
	group.POST(generated.GinPath("vmlab.instance.start"), handler.StartInstance)
	group.POST(generated.GinPath("vmlab.instance.stop"), handler.StopInstance)
	group.POST(generated.GinPath("vmlab.instance.restart"), handler.RestartInstance)
	group.POST(generated.GinPath("vmlab.instance.reconcile"), handler.ReconcileInstance)
	group.POST(generated.GinPath("vmlab.instance.delete"), handler.DeleteInstance)
	group.POST(generated.GinPath("vmlab.instance.workspace-host"), handler.ManageWorkspaceHostRecord)
	group.POST(generated.GinPath("vmlab.instance.label"), handler.SetLabel)
	group.POST("/vmlab/instances/:instanceId/force-stop", handler.ForceStopInstance)
	group.POST("/vmlab/instances/:instanceId/autostart", handler.SetAutostart)
	group.GET("/vmlab/instances/:instanceId/stats", handler.InstanceStats)
	group.GET("/vmlab/instances/:instanceId/snapshots", handler.ListSnapshots)
	group.POST("/vmlab/instances/:instanceId/snapshots", handler.CreateSnapshot)
	group.POST("/vmlab/instances/:instanceId/snapshots/:name/revert", handler.RevertSnapshot)
	group.DELETE("/vmlab/instances/:instanceId/snapshots/:name", handler.DeleteSnapshot)
	group.POST("/vmlab/instances/:instanceId/resize", handler.ResizeInstance)
	group.GET("/vmlab/instances/:instanceId/backups", handler.ListBackups)
	group.POST("/vmlab/instances/:instanceId/backups", handler.CreateBackup)
	group.DELETE("/vmlab/instances/:instanceId/backups/:name", handler.DeleteBackup)
	group.POST("/vmlab/instances/:instanceId/media", handler.ChangeMedia)
	group.POST("/vmlab/instances/:instanceId/egress", handler.SetEgress)
	group.GET("/vmlab/instances/:instanceId/vnc", handler.InstanceVNC)
	group.POST("/vmlab/instances/:instanceId/ttl", handler.SetTTL)
	group.GET("/vmlab/quota", handler.GetQuota)
	group.PUT("/vmlab/quota", handler.SetQuota)
}

func (h *VMLabHandler) Images(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "images": h.service.ListImages()})
}

func (h *VMLabHandler) DownloadImage(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	task, err := h.service.StartImageDownload(c.Request.Context(), actor, c.Param("imageId"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
}

func (h *VMLabHandler) Capacity(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	capacity, measuredAt, facts, err := h.service.RefreshCapacity(c.Request.Context())
	if err != nil {
		// The client intentionally receives a bounded error message, while the
		// server log keeps the typed cause needed to diagnose PostgreSQL,
		// executor, and stale-capacity failures without exposing host details.
		logctx.Error(c.Request.Context(), "VM lab capacity refresh failed", "error", err)
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "capacity": capacity, "measuredAt": measuredAt.UTC(), "executorReady": facts.Ready(), "executorReason": facts.Reason})
}

func (h *VMLabHandler) Instances(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	items, err := h.service.ListInstances(c.Request.Context(), actor)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instances": items})
}

func (h *VMLabHandler) Networks(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	items, err := h.service.ListNetworks(c.Request.Context())
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "networks": items})
}

func (h *VMLabHandler) CreateNetwork(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var input vmlab.NetworkSpec
	if err := decodeVMLabJSON(c, &input); err != nil {
		writeVMLabError(c, vmlab.ErrInvalidInput)
		return
	}
	item, err := h.service.CreateNetwork(c.Request.Context(), actor, input)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "network": item})
}

func (h *VMLabHandler) CreateInstance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var input vmlab.CreateRequest
	if err := decodeVMLabJSON(c, &input); err != nil {
		writeVMLabError(c, vmlab.ErrInvalidInput)
		return
	}
	task, instance, err := h.service.StartCreate(c.Request.Context(), actor, input)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task, "instance": instance})
}

func (h *VMLabHandler) StartInstance(c *gin.Context) { h.powerInstance(c, vmlab.PowerStart) }

func (h *VMLabHandler) RestartInstance(c *gin.Context) { h.powerInstance(c, vmlab.PowerRestart) }

func (h *VMLabHandler) StopInstance(c *gin.Context) { h.powerInstance(c, vmlab.PowerStop) }

func (h *VMLabHandler) ReconcileInstance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	instance, err := h.service.ReconcilePowerOperation(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instance})
}

func (h *VMLabHandler) DeleteInstance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var input vmlab.DeleteRequest
	if err := decodeVMLabJSON(c, &input); err != nil {
		writeVMLabError(c, vmlab.ErrInvalidInput)
		return
	}
	task, instance, err := h.service.StartDeleteOperation(c.Request.Context(), actor, c.Param("instanceId"), input)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task, "instance": instance})
}

func (h *VMLabHandler) ManageWorkspaceHostRecord(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var input struct {
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	if err := decodeVMLabJSON(c, &input); err != nil {
		writeVMLabError(c, vmlab.ErrInvalidInput)
		return
	}
	instance, err := h.service.ManageWorkspaceHostRecord(c.Request.Context(), actor, c.Param("instanceId"), input.Action, input.Confirm)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instance})
}

// SetLabel saves the group and note a person gave a VM.
func (h *VMLabHandler) SetLabel(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var input vmlab.Label
	if err := decodeVMLabJSON(c, &input); err != nil {
		writeVMLabError(c, vmlab.ErrInvalidInput)
		return
	}
	instance, err := h.service.SetLabel(c.Request.Context(), actor, c.Param("instanceId"), input)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instance})
}

func (h *VMLabHandler) powerInstance(c *gin.Context, operation vmlab.PowerOperation) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var input struct {
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := decodeVMLabJSON(c, &input); err != nil {
		writeVMLabError(c, vmlab.ErrInvalidInput)
		return
	}
	task, instance, err := h.service.StartPowerOperation(c.Request.Context(), actor, c.Param("instanceId"), operation, input.IdempotencyKey)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task, "instance": instance})
}

func decodeVMLabJSON(c *gin.Context, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request must contain exactly one JSON value")
	}
	return nil
}

func vmlabCapacityFailureMessage(failure *vmlab.CapacityError) string {
	if failure == nil {
		return "虚拟机容量不足，请刷新容量信息后重试。"
	}
	switch failure.Resource {
	case vmlab.CapacityResourceCPU:
		return fmt.Sprintf("CPU预算不足：申请 %d vCPU，可分配 %d vCPU，缺少 %d vCPU。请释放CPU预算或选择资源更多的宿主机后重试。", failure.Requested, failure.Available, failure.Deficit)
	case vmlab.CapacityResourceMemory:
		return fmt.Sprintf("内存预算不足：申请 %s，可分配 %s，缺少 %s。请释放宿主机内存或为虚拟机宿主增加内存后重试。", formatVMLabCapacityBytes(failure.Requested), formatVMLabCapacityBytes(failure.Available), formatVMLabCapacityBytes(failure.Deficit))
	case vmlab.CapacityResourceDisk:
		return fmt.Sprintf("磁盘预算不足：申请 %s，可分配 %s，缺少 %s。请为 VM_DATA_DIR 所在文件系统增加至少 %s 可用空间并保留 2 GiB 安全余量，或挂载专用虚拟机数据盘后重试。", formatVMLabCapacityBytes(failure.Requested), formatVMLabCapacityBytes(failure.Available), formatVMLabCapacityBytes(failure.Deficit), formatVMLabCapacityBytes(failure.Deficit))
	default:
		return "虚拟机容量不足，请刷新容量信息并检查宿主资源预算后重试。"
	}
}

func formatVMLabCapacityBytes(value uint64) string {
	if value >= vmlab.GiB {
		return fmt.Sprintf("%.2f GiB", float64(value)/float64(vmlab.GiB))
	}
	mib := (value + vmlab.MiB - 1) / vmlab.MiB
	return fmt.Sprintf("%d MiB", mib)
}
func writeVMLabError(c *gin.Context, err error) {
	attachCause(c, err)
	switch {
	case errors.Is(err, vmlab.ErrInvalidInput):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid virtual machine lab request"})
	case errors.Is(err, vmlab.ErrCredentialNotUsable):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "select a managed SSH private-key credential matching the VM username"})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "the current user is not authorized for this virtual machine"})
	case errors.Is(err, vmlab.ErrImageNotImported):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "download and import the verified official image before creating a VM"})
	case errors.Is(err, vmlab.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "virtual machine resource was not found"})
	case errors.Is(err, vmlab.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "virtual machine request conflicts with an existing resource"})
	case errors.Is(err, vmlab.ErrNoCapacity):
		var capacityFailure *vmlab.CapacityError
		if errors.As(err, &capacityFailure) && capacityFailure != nil {
			c.JSON(http.StatusConflict, gin.H{
				"success": false, "message": vmlabCapacityFailureMessage(capacityFailure),
			})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "virtual machine capacity is unavailable or host reservations changed; refresh capacity and retry"})
	case errors.Is(err, vmlab.ErrGuestNotReady):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": vmlab.GuestReadinessMessage(err)})
	case errors.Is(err, vmlab.ErrUnavailable), errors.Is(err, vmlab.ErrTaskUnavailable), errors.Is(err, vmlab.ErrCapacityStale), errors.Is(err, vmlab.ErrExecutorUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "virtual machine lab is unavailable or host capacity is stale"})
	default:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "virtual machine lab request failed"})
	}
}

// writeVMLabOff answers every VM Lab request on a panel that started without
// it (no KVM on this server), so the page shows that once instead of errors.
func writeVMLabOff(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "vmlab_off", "message": "virtual machine lab is off on this server: it has no KVM hardware virtualization"})
}
