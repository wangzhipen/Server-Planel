package api

import (
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// Network overview, add-ons, sites through the panel's Nginx and image
// registry credentials (step 6 of the K8s module).

func RegisterK8sNetworkRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.network"), handler.Network)
	group.POST(generated.GinPath("k8s.addons"), handler.Addon)
	group.POST(generated.GinPath("k8s.routes.publish"), handler.PublishRoute)
	group.POST(generated.GinPath("k8s.routes.remove"), handler.RemoveRoute)
	group.GET(generated.GinPath("k8s.registries.list"), handler.Registries)
	group.POST(generated.GinPath("k8s.registries.plan"), handler.RegistryPlan)
	group.POST(generated.GinPath("k8s.registries.apply"), handler.RegistryApply)
}

func (h *K8sHandler) Network(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	network, err := h.service.Network(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "network": network})
}

func (h *K8sHandler) Addon(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sAddonInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	task, err := h.service.StartAddon(c.Request.Context(), actor, c.Param("clusterId"), k8s.AddonParams{Addon: input.Addon, Remove: input.Remove, Email: strings.TrimSpace(input.Email)})
	if err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task})
}

func (h *K8sHandler) PublishRoute(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRouteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	route, err := h.service.PublishRoute(c.Request.Context(), actor, c.Param("clusterId"), k8s.RouteInput{Domain: input.Domain, Namespace: input.Namespace, Ingress: input.Ingress, HTTPS: input.Https, ForceHTTPS: input.ForceHttps})
	if err != nil {
		if route.Domain != "" {
			// Published, but the certificate request failed.
			c.JSON(http.StatusOK, gin.H{"success": true, "route": route, "message": err.Error()})
			return
		}
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "route": route})
}

func (h *K8sHandler) RemoveRoute(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRouteRemove
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	if err := h.service.UnpublishRoute(c.Request.Context(), actor, c.Param("clusterId"), input.Domain); err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) Registries(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	registries, err := h.service.Registries(c.Request.Context(), actor, c.Param("clusterId"), strings.TrimSpace(c.Query("namespace")))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "registries": registries})
}

func registryInput(input generated.V8K8sRegistryInput) k8s.RegistryInput {
	return k8s.RegistryInput{Name: strings.TrimSpace(input.Name), Namespaces: input.Namespaces, Server: input.Server, Username: input.Username, Password: input.Password}
}

func (h *K8sHandler) RegistryPlan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRegistryInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	objects, err := k8s.RegistryObjects(registryInput(input))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	plan, err := h.service.Plan(c.Request.Context(), actor, c.Param("clusterId"), objects)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *K8sHandler) RegistryApply(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRegistryInput
	if err := c.ShouldBindJSON(&input); err != nil || input.Digest == "" {
		badRequest(c, "preview the change first")
		return
	}
	objects, err := k8s.RegistryObjects(registryInput(input))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	results, err := h.service.Apply(c.Request.Context(), actor, c.Param("clusterId"), k8s.ApplyInput{Objects: objects, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver, Action: "k8s.registry.save"})
	if err != nil {
		writeChangeError(c, err, results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}
