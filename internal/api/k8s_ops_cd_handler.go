package api

import (
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// RegisterK8sOpsCDRoutes registers the final K8s completion routes:
// KA5 log retention stack, KC3 external drift tracking, KC5 node blackbox link,
// KB6 in-cluster managed databases, KB7 backup verification drills, and
// KC6 cluster handover documentation.
func RegisterK8sOpsCDRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	// KA5 Historical Log Retention Stack
	group.GET(generated.GinPath("k8s.logretention.status"), handler.LogRetentionStatus)
	group.POST(generated.GinPath("k8s.logretention.plan"), handler.PlanLogRetention)
	group.POST(generated.GinPath("k8s.logretention.apply"), handler.ApplyLogRetention)
	group.POST(generated.GinPath("k8s.logretention.query"), handler.QueryStoredLogs)
	// KC3 External Drift Tracking
	group.GET(generated.GinPath("k8s.drift.list"), handler.ExternalChanges)
	// KC5 Node Blackbox Link
	group.GET(generated.GinPath("k8s.nodehealth.list"), handler.NodeHealthLinks)
	group.POST(generated.GinPath("k8s.nodehealth.seal"), handler.SealNodeBlackbox)
	// KB6 Cluster Managed Databases
	group.GET(generated.GinPath("k8s.clusterdb.list"), handler.ListClusterDatabases)
	group.POST(generated.GinPath("k8s.clusterdb.plan"), handler.PlanClusterDatabase)
	group.POST(generated.GinPath("k8s.clusterdb.apply"), handler.ApplyClusterDatabase)
	// KB7 Backup Verification Drills
	group.GET(generated.GinPath("k8s.backupverify.list"), handler.ListBackupVerifications)
	group.POST(generated.GinPath("k8s.backupverify.run"), handler.VerifyClusterBackup)
	// KC6 Cluster Handover Document
	group.GET(generated.GinPath("k8s.handover.get"), handler.ClusterHandover)
}

func (h *K8sHandler) LogRetentionStatus(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	status, err := h.service.LogRetentionStatus(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "status": status})
}

func (h *K8sHandler) PlanLogRetention(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sLogRetentionInstallInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid log retention request"})
		return
	}
	plan, objects, err := h.service.PlanLogRetention(c.Request.Context(), actor, c.Param("clusterId"), k8s.LogRetentionInstallInput{
		RetentionDays: input.RetentionDays,
		DiskLimitGiB:  input.DiskLimitGiB,
		StorageClass:  input.StorageClass,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan, "objects": objects})
}

func (h *K8sHandler) ApplyLogRetention(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sLogRetentionInstallInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid log retention request"})
		return
	}
	results, err := h.service.ApplyLogRetention(c.Request.Context(), actor, c.Param("clusterId"), k8s.LogRetentionInstallInput{
		RetentionDays: input.RetentionDays,
		DiskLimitGiB:  input.DiskLimitGiB,
		StorageClass:  input.StorageClass,
		Digest:        input.Digest,
		Confirmed:     input.Confirmed,
		TakeOver:      input.TakeOver,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) QueryStoredLogs(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sLogRetentionQueryInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid log query request"})
		return
	}
	result, err := h.service.QueryStoredLogs(c.Request.Context(), actor, c.Param("clusterId"), k8s.LogRetentionQueryInput{
		Namespace:    input.Namespace,
		Pod:          input.Pod,
		Keyword:      input.Keyword,
		SinceMinutes: input.SinceMinutes,
		Limit:        input.Limit,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *K8sHandler) ExternalChanges(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	report, err := h.service.ExternalChanges(c.Request.Context(), actor, c.Param("clusterId"), c.Query("namespace"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *K8sHandler) NodeHealthLinks(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	report, err := h.service.NodeHealthLinks(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *K8sHandler) SealNodeBlackbox(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	hostID, err := h.service.SealNodeBlackbox(c.Request.Context(), actor, c.Param("clusterId"), strings.TrimSpace(c.Param("nodeName")))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID})
}

func (h *K8sHandler) ListClusterDatabases(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	dbs, err := h.service.ListClusterDatabases(c.Request.Context(), actor, c.Param("clusterId"), c.Query("namespace"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "databases": dbs})
}

func (h *K8sHandler) PlanClusterDatabase(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sClusterDBInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid cluster database request"})
		return
	}
	plan, objects, err := h.service.PlanClusterDatabase(c.Request.Context(), actor, c.Param("clusterId"), k8s.ClusterDBInput{
		Namespace:      input.Namespace,
		Name:           input.Name,
		Engine:         input.Engine,
		Version:        input.Version,
		Database:       input.Database,
		Username:       input.Username,
		Password:       input.Password,
		StorageGiB:     input.StorageGiB,
		StorageClass:   input.StorageClass,
		Replicas:       input.Replicas,
		BackupSchedule: input.BackupSchedule,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan, "objects": objects})
}

func (h *K8sHandler) ApplyClusterDatabase(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sClusterDBInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid cluster database request"})
		return
	}
	results, err := h.service.ApplyClusterDatabase(c.Request.Context(), actor, c.Param("clusterId"), k8s.ClusterDBInput{
		Namespace:      input.Namespace,
		Name:           input.Name,
		Engine:         input.Engine,
		Version:        input.Version,
		Database:       input.Database,
		Username:       input.Username,
		Password:       input.Password,
		StorageGiB:     input.StorageGiB,
		StorageClass:   input.StorageClass,
		Replicas:       input.Replicas,
		BackupSchedule: input.BackupSchedule,
		Digest:         input.Digest,
		Confirmed:      input.Confirmed,
		TakeOver:       input.TakeOver,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) ListBackupVerifications(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	list, err := h.service.ListBackupVerifications(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "verifications": list})
}

func (h *K8sHandler) VerifyClusterBackup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sBackupVerifyInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid backup verification request"})
		return
	}
	report, err := h.service.VerifyClusterBackup(c.Request.Context(), actor, c.Param("clusterId"), k8s.BackupVerifyInput{
		ExportID:  input.ExportId,
		Namespace: input.Namespace,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *K8sHandler) ClusterHandover(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	doc, err := h.service.GenerateHandoverDocument(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "document": doc})
}
