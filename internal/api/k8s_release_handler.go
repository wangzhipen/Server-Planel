package api

import (
	"errors"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// Releases (design KA4): canary and blue-green rollouts watched step by
// step.

// RegisterK8sReleaseRoutes adds the release routes.
func RegisterK8sReleaseRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.releases.list"), handler.Releases)
	group.GET(generated.GinPath("k8s.releases.options"), handler.ReleaseOptions)
	group.POST(generated.GinPath("k8s.releases.start"), handler.StartRelease)
	group.GET(generated.GinPath("k8s.releases.get"), handler.Release)
	group.POST(generated.GinPath("k8s.releases.promote"), handler.PromoteRelease)
	group.POST(generated.GinPath("k8s.releases.revert"), handler.RevertRelease)
	group.POST(generated.GinPath("k8s.releases.cleanup"), handler.CleanupRelease)
}

func writeReleaseError(c *gin.Context, err error) {
	if errors.Is(err, k8s.ErrConflict) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
		return
	}
	writeK8sError(c, err)
}

func (h *K8sHandler) Releases(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	list, err := h.service.Releases(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeReleaseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "releases": list})
}

func (h *K8sHandler) ReleaseOptions(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	options, err := h.service.ReleaseOptions(c.Request.Context(), actor, c.Param("clusterId"), c.Query("namespace"), c.Query("name"))
	if err != nil {
		if errors.Is(err, k8s.ErrInvalid) {
			// The dialog shows why a release is not possible.
			c.JSON(http.StatusOK, gin.H{"success": true, "options": options})
			return
		}
		writeReleaseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "options": options})
}

func (h *K8sHandler) StartRelease(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sReleaseInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	result, err := h.service.StartRelease(c.Request.Context(), actor, c.Param("clusterId"), k8s.ReleaseInput{
		ID: input.ID, Namespace: input.Namespace, Name: input.Name, Container: input.Container, Image: input.Image,
		Strategy: input.Strategy, Weights: input.Weights, StepMinutes: input.StepMinutes,
		Preview: input.Preview, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver,
	})
	if err != nil {
		writeReleaseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "id": result.ID, "plan": result.Plan, "options": result.Options, "release": result.Release})
}

func (h *K8sHandler) Release(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	release, err := h.service.GetRelease(c.Request.Context(), actor, c.Param("clusterId"), c.Param("releaseId"))
	if err != nil {
		writeReleaseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "release": release})
}

func (h *K8sHandler) releaseDecision(c *gin.Context, decide func(*gin.Context, string, string) (k8s.Release, error)) {
	release, err := decide(c, c.Param("clusterId"), c.Param("releaseId"))
	if err != nil {
		writeReleaseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "release": release})
}

func (h *K8sHandler) PromoteRelease(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	h.releaseDecision(c, func(c *gin.Context, cluster, id string) (k8s.Release, error) {
		return h.service.PromoteRelease(c.Request.Context(), actor, cluster, id)
	})
}

func (h *K8sHandler) RevertRelease(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	h.releaseDecision(c, func(c *gin.Context, cluster, id string) (k8s.Release, error) {
		return h.service.RevertRelease(c.Request.Context(), actor, cluster, id)
	})
}

func (h *K8sHandler) CleanupRelease(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	h.releaseDecision(c, func(c *gin.Context, cluster, id string) (k8s.Release, error) {
		return h.service.CleanupRelease(c.Request.Context(), actor, cluster, id)
	})
}
