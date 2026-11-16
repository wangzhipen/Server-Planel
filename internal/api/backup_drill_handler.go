package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/restoredrill"
	"github.com/gin-gonic/gin"
)

// BackupDrillHandler serves restore drills (design V): the archive check
// the backup center always had, and the restore into a throwaway virtual
// machine. Administrators only.
type BackupDrillHandler struct {
	Service *backupcenter.Service
	Runner  *restoredrill.Runner
}

func RegisterBackupDrillRoutes(group *gin.RouterGroup, handler *BackupDrillHandler) {
	group.POST(generated.GinPath("backups.policy.drills.run"), handler.Run)
	group.GET(generated.GinPath("backups.policy.drills"), handler.List)
	group.GET(generated.GinPath("backups.drill.detail"), handler.Get)
	group.POST(generated.GinPath("backups.drill.cancel"), handler.Cancel)
	group.POST(generated.GinPath("backups.drill.cleanup"), handler.Cleanup)
	group.GET(generated.GinPath("backups.drill.sandboxes"), handler.Sandboxes)
}

func (h *BackupDrillHandler) ready(c *gin.Context) bool {
	if h == nil || h.Service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "备份服务不可用"})
		return false
	}
	return true
}

func writeDrillError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, restoredrill.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只有管理员可以运行还原验证"})
	case errors.Is(err, restoredrill.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "已有一个还原验证在进行，一次只跑一个"})
	case errors.Is(err, restoredrill.ErrFinished):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这次演练已经结束"})
	case errors.Is(err, restoredrill.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "演练记录不存在"})
	default:
		writeBackupError(c, err)
	}
}

// Run starts a drill of a policy: mode "archive" checks the newest backup
// file as before; "vm" restores it into a throwaway machine.
func (h *BackupDrillHandler) Run(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) || !h.ready(c) {
		return
	}
	var input struct {
		Mode string `json:"mode"`
	}
	_ = c.ShouldBindJSON(&input)
	switch input.Mode {
	case "", backupcenter.DrillModeArchive:
		drill, err := h.Service.RunDrill(c.Request.Context(), actor, c.Param("policyId"), "manual")
		if err != nil {
			writeBackupError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "drill": drill})
	case backupcenter.DrillModeVM:
		if h.Runner == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "没有可用的虚拟机沙箱"})
			return
		}
		drill, err := h.Runner.Start(c.Request.Context(), actor, c.Param("policyId"), "manual")
		if err != nil {
			writeDrillError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "drill": drill})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "演练方式无效"})
	}
}

func (h *BackupDrillHandler) List(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) || !h.ready(c) {
		return
	}
	if _, err := h.Service.GetPolicyForActor(c.Request.Context(), actor, c.Param("policyId")); err != nil {
		writeBackupError(c, err)
		return
	}
	drills, err := h.Service.RecentDrills(c.Request.Context(), c.Param("policyId"), 50)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	if drills == nil {
		drills = []backupcenter.Drill{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "drills": drills})
}

func (h *BackupDrillHandler) Get(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok || !requireAdmin(c) || !h.ready(c) {
		return
	}
	drill, err := h.Service.DrillReport(c.Request.Context(), c.Param("drillId"))
	if err != nil {
		writeDrillError(c, restoredrill.ErrNotFound)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "drill": drill})
}

func (h *BackupDrillHandler) Cancel(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) || !h.ready(c) {
		return
	}
	if h.Runner == nil {
		writeDrillError(c, restoredrill.ErrNotFound)
		return
	}
	if err := h.Runner.Cancel(c.Request.Context(), actor, c.Param("drillId")); err != nil {
		writeDrillError(c, err)
		return
	}
	drill, _ := h.Service.DrillReport(c.Request.Context(), c.Param("drillId"))
	c.JSON(http.StatusOK, gin.H{"success": true, "drill": drill})
}

// Cleanup tries again to remove the machine of a drill whose clean-up failed.
func (h *BackupDrillHandler) Cleanup(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) || !h.ready(c) {
		return
	}
	if h.Runner == nil {
		writeDrillError(c, restoredrill.ErrNotFound)
		return
	}
	drill, err := h.Runner.RetryCleanup(c.Request.Context(), actor, c.Param("drillId"))
	if err != nil {
		writeDrillError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "drill": drill})
}

// Sandboxes lists where a drill machine can be made; the restore-to-VM
// option shows only when one is ready.
func (h *BackupDrillHandler) Sandboxes(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok || !requireAdmin(c) {
		return
	}
	out := []restoredrill.SandboxInfo{}
	running := ""
	if h != nil && h.Runner != nil {
		out = h.Runner.Available(c.Request.Context())
		running = h.Runner.Running()
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "sandboxes": out, "running": running})
}
