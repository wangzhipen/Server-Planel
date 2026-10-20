package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

type K8sHandler struct{ service *k8s.Service }

func NewK8sHandler(service *k8s.Service) *K8sHandler { return &K8sHandler{service: service} }

func RegisterK8sRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.clusters.list"), handler.Clusters)
	group.POST(generated.GinPath("k8s.clusters.create"), handler.Create)
	group.PATCH(generated.GinPath("k8s.clusters.update"), handler.Rename)
	group.DELETE(generated.GinPath("k8s.clusters.delete"), handler.Delete)
	group.POST(generated.GinPath("k8s.clusters.reconnect"), handler.Reconnect)
	group.GET(generated.GinPath("k8s.overview"), handler.Overview)
	group.GET(generated.GinPath("k8s.resources.list"), handler.List)
	group.GET(generated.GinPath("k8s.resources.get"), handler.Get)
	group.GET(generated.GinPath("k8s.watch"), handler.Watch)
}

func (h *K8sHandler) actor(c *gin.Context) (hosts.User, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return actor, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "kubernetes module unavailable"})
		return actor, false
	}
	return actor, true
}

func writeK8sError(c *gin.Context, err error) {
	status := http.StatusBadGateway
	switch {
	case errors.Is(err, k8s.ErrDenied), errors.Is(err, hosts.ErrDenied):
		status = http.StatusForbidden
	case errors.Is(err, k8s.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, k8s.ErrInvalid), errors.Is(err, k8s.ErrPathDenied):
		status = http.StatusBadRequest
	case errors.Is(err, k8s.ErrUnavailable), errors.Is(err, k8s.ErrNotReady):
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, gin.H{"success": false, "message": err.Error()})
}

func (h *K8sHandler) Clusters(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	clusters, err := h.service.Clusters(c.Request.Context(), actor)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "clusters": clusters, "resources": k8s.Resources})
}

func (h *K8sHandler) Create(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sClusterInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	var cluster k8s.Cluster
	var err error
	switch input.Mode {
	case "agent":
		cluster, err = h.service.AddAgent(c.Request.Context(), actor, k8s.AddAgentInput{Name: input.Name, HostID: input.HostID})
	case "direct":
		cluster, err = h.service.AddDirect(c.Request.Context(), actor, k8s.AddDirectInput{Name: input.Name, Kubeconfig: input.Kubeconfig, Context: input.Context, RelayHostID: input.RelayHostId})
	default:
		err = fmt.Errorf("%w: mode must be agent or direct", k8s.ErrInvalid)
	}
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "cluster": cluster})
}

func (h *K8sHandler) Rename(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sClusterRename
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	cluster, err := h.service.Rename(c.Request.Context(), actor, c.Param("clusterId"), input.Name)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "cluster": cluster})
}

func (h *K8sHandler) Delete(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.Remove(c.Request.Context(), actor, c.Param("clusterId"), c.Query("cleanup") == "1"); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) Reconnect(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sReconnectInput
	_ = c.ShouldBindJSON(&input)
	cluster, err := h.service.Reconnect(c.Request.Context(), actor, c.Param("clusterId"), input.Kubeconfig, input.Context)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "cluster": cluster})
}

func (h *K8sHandler) Overview(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	overview, err := h.service.Overview(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "overview": overview})
}

func (h *K8sHandler) List(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	result, err := h.service.List(c.Request.Context(), actor, c.Param("clusterId"), c.Param("resource"), k8s.ListOptions{
		Namespace: c.Query("namespace"), LabelSelector: c.Query("labelSelector"), FieldSelector: c.Query("fieldSelector"), Limit: limit, Continue: c.Query("continue"),
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "resource": result.Resource, "items": result.Items, "continue": result.Continue, "resourceVersion": result.ResourceVersion})
}

func (h *K8sHandler) Get(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	detail, err := h.service.Get(c.Request.Context(), actor, c.Param("clusterId"), c.Param("resource"), c.Query("namespace"), c.Param("name"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "detail": detail})
}

// Watch streams list changes as server-sent events. The browser's
// EventSource reconnects on its own; every connection starts with a RESET.
func (h *K8sHandler) Watch(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	events, cancel, err := h.service.Subscribe(c.Request.Context(), actor, c.Param("clusterId"), c.Query("resource"), c.Query("namespace"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	defer cancel()
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	write := func(event k8s.Event) bool {
		data, err := json.Marshal(event)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", data); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case event, open := <-events:
			if !open {
				// Fell behind or the cluster was removed: the browser
				// reconnects and starts from a fresh snapshot.
				return
			}
			if !write(event) {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(c.Writer, ": ping\n\n"); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

