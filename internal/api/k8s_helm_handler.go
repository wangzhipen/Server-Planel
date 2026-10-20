package api

import (
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/gin-gonic/gin"
)

// Helm releases (step 7 of the K8s module).

func RegisterK8sHelmRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.helm.releases"), handler.HelmReleases)
	group.GET(generated.GinPath("k8s.helm.release"), handler.HelmRelease)
	group.POST(generated.GinPath("k8s.helm.chart"), handler.HelmChart)
	group.POST(generated.GinPath("k8s.helm.plan"), handler.HelmPlan)
	group.POST(generated.GinPath("k8s.helm.apply"), handler.HelmApply)
	group.POST(generated.GinPath("k8s.helm.rollback.plan"), handler.HelmRollbackPlan)
	group.POST(generated.GinPath("k8s.helm.rollback.apply"), handler.HelmRollbackApply)
	group.POST(generated.GinPath("k8s.helm.uninstall"), handler.HelmUninstall)
}

// maxChartUpload bounds an uploaded chart archive (base64 in JSON).
const maxChartUpload = 4 << 20

func helmBody(c *gin.Context) (generated.V8K8sHelmInput, k8s.HelmSource, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)
	var input generated.V8K8sHelmInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return input, k8s.HelmSource{}, false
	}
	source := k8s.HelmSource{ChartRef: k8s.ChartRef{Repo: strings.TrimSpace(input.Repo), Chart: strings.TrimSpace(input.Chart), Version: strings.TrimSpace(input.Version)}}
	if input.Upload != "" {
		data, err := base64.StdEncoding.DecodeString(input.Upload)
		if err != nil || len(data) > maxChartUpload {
			badRequest(c, "the chart archive must be a .tgz of at most 4 MB")
			return input, source, false
		}
		source = k8s.HelmSource{Upload: data}
	}
	return input, source, true
}

func (h *K8sHandler) HelmReleases(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	releases, err := h.service.HelmReleases(c.Request.Context(), actor, c.Param("clusterId"), strings.TrimSpace(c.Query("namespace")))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "releases": releases})
}

func (h *K8sHandler) HelmRelease(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	release, err := h.service.HelmReleaseInfo(c.Request.Context(), actor, c.Param("clusterId"), c.Query("namespace"), c.Query("name"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "release": release})
}

func (h *K8sHandler) HelmChart(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	_, source, ok := helmBody(c)
	if !ok {
		return
	}
	chart, err := h.service.HelmChart(c.Request.Context(), actor, source)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "chart": chart})
}

func helmInput(input generated.V8K8sHelmInput, source k8s.HelmSource) k8s.HelmInput {
	return k8s.HelmInput{Namespace: strings.TrimSpace(input.Namespace), Release: strings.TrimSpace(input.Release), Source: source, Values: input.Values,
		Apply: k8s.ApplyInput{Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver}}
}

func (h *K8sHandler) HelmPlan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	input, source, ok := helmBody(c)
	if !ok {
		return
	}
	result, err := h.service.HelmPlan(c.Request.Context(), actor, c.Param("clusterId"), helmInput(input, source))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *K8sHandler) HelmApply(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	input, source, ok := helmBody(c)
	if !ok {
		return
	}
	if input.Digest == "" {
		badRequest(c, "preview the change first")
		return
	}
	result, err := h.service.HelmApply(c.Request.Context(), actor, c.Param("clusterId"), helmInput(input, source))
	if err != nil {
		writeChangeError(c, err, result.Results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func rollbackInput(input generated.V8K8sHelmRollback) k8s.HelmRollbackInput {
	return k8s.HelmRollbackInput{Namespace: input.Namespace, Release: input.Release, Revision: int(input.Revision), Apply: k8s.ApplyInput{Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver}}
}

func (h *K8sHandler) HelmRollbackPlan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sHelmRollback
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	result, err := h.service.HelmRollbackPlan(c.Request.Context(), actor, c.Param("clusterId"), rollbackInput(input))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *K8sHandler) HelmRollbackApply(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sHelmRollback
	if err := c.ShouldBindJSON(&input); err != nil || input.Digest == "" {
		badRequest(c, "preview the change first")
		return
	}
	result, err := h.service.HelmRollback(c.Request.Context(), actor, c.Param("clusterId"), rollbackInput(input))
	if err != nil {
		writeChangeError(c, err, result.Results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *K8sHandler) HelmUninstall(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sHelmUninstall
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	results, err := h.service.HelmUninstall(c.Request.Context(), actor, c.Param("clusterId"), input.Namespace, input.Release, input.ConfirmName)
	if err != nil {
		writeChangeError(c, err, results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

// Converting market Docker apps to Kubernetes objects.

func RegisterK8sConvertRoutes(group *gin.RouterGroup) {
	group.GET(generated.GinPath("k8s.convert.apps"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true, "apps": k8s.ConvertibleApps()})
	})
	group.POST(generated.GinPath("k8s.convert"), func(c *gin.Context) {
		var input generated.V8K8sConvertInput
		if err := c.ShouldBindJSON(&input); err != nil {
			badRequest(c, "invalid request")
			return
		}
		app, ok := market.ComposeAppByID(input.App)
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "unknown app"})
			return
		}
		namespace := strings.TrimSpace(input.Namespace)
		if namespace != "" && !k8sNamespace.MatchString(namespace) {
			badRequest(c, "invalid namespace")
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "result": k8s.ConvertApp(app, namespace, input.Mirror, nil)})
	})
}

var k8sNamespace = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
