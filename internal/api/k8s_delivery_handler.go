package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/blueprint"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/gin-gonic/gin"
)

// Delivery (design KA1–KA3): readiness, code to image and K8s blueprints.

// RegisterK8sDeliveryRoutes adds the readiness, build and K8s blueprint
// routes.
func RegisterK8sDeliveryRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.readiness"), handler.Readiness)
	group.GET(generated.GinPath("k8s.builds"), handler.Builds)
	group.POST(generated.GinPath("k8s.builds.source.save"), handler.SaveBuildSource)
	group.DELETE(generated.GinPath("k8s.builds.source.delete"), handler.DeleteBuildSource)
	group.POST(generated.GinPath("k8s.builds.source.secret"), handler.RotateBuildSecret)
	group.POST(generated.GinPath("k8s.builds.start"), handler.StartBuild)
	group.POST(generated.GinPath("k8s.builds.cancel"), handler.CancelBuild)
	group.GET(generated.GinPath("k8s.builds.log"), handler.BuildLog)
	group.PUT(generated.GinPath("k8s.builds.settings"), handler.SaveBuildSettings)
	group.POST(generated.GinPath("k8s.builds.registry"), handler.SetBuildRegistry)
	group.GET(generated.GinPath("k8s.blueprints.list"), handler.K8sBlueprints)
	group.POST(generated.GinPath("k8s.blueprints.plan"), handler.PlanK8sBlueprint)
	group.POST(generated.GinPath("k8s.blueprints.apply"), handler.ApplyK8sBlueprint)
}

// BuildWebhookPath is where a source's push webhook is served.
func BuildWebhookPath(sourceID string) string { return "/hooks/k8s-build/" + sourceID }

var k8sBlueprints = blueprint.K8sBuiltin()

func (h *K8sHandler) Readiness(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	readiness, err := h.service.Readiness(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "readiness": readiness})
}

func (h *K8sHandler) Builds(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	view, err := h.service.Builds(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "builds": view})
}

func (h *K8sHandler) SaveBuildSource(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sBuildSourceInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	source := k8s.BuildSourceInput{BuildSource: k8s.BuildSource{
		ID: input.ID, Name: strings.TrimSpace(input.Name), Repo: input.Repo, Ref: input.Ref, Context: input.Context,
		Dockerfile: input.Dockerfile, Template: input.Template, Image: input.Image, Push: input.Push,
	}, GitToken: input.GitToken, ClearToken: input.ClearToken}
	if len(input.Target) > 0 {
		var target k8s.BuildTarget
		data, _ := json.Marshal(input.Target)
		if json.Unmarshal(data, &target) != nil {
			badRequest(c, "invalid target")
			return
		}
		if target.Name != "" {
			source.Target = &target
		}
	}
	saved, secret, err := h.service.SaveBuildSource(c.Request.Context(), actor, c.Param("clusterId"), source)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "source": saved, "secret": secret, "webhookPath": BuildWebhookPath(saved.ID)})
}

func (h *K8sHandler) DeleteBuildSource(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.DeleteBuildSource(c.Request.Context(), actor, c.Param("clusterId"), c.Param("sourceId")); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) RotateBuildSecret(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	secret, err := h.service.RotateBuildSecret(c.Request.Context(), actor, c.Param("clusterId"), c.Param("sourceId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "secret": secret, "webhookPath": BuildWebhookPath(c.Param("sourceId"))})
}

func (h *K8sHandler) StartBuild(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	build, err := h.service.StartBuild(c.Request.Context(), actor, c.Param("clusterId"), c.Param("sourceId"), "manual")
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "build": build})
}

func (h *K8sHandler) CancelBuild(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	build, err := h.service.CancelBuild(c.Request.Context(), actor, c.Param("clusterId"), c.Param("buildId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "build": build})
}

func (h *K8sHandler) SaveBuildSettings(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sBuildSettingsInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	settings, err := h.service.SaveBuildSettings(c.Request.Context(), actor, c.Param("clusterId"), k8s.BuildSettings{
		Concurrency: input.Concurrency, CPU: input.Cpu, Memory: input.Memory, TimeoutMinutes: input.TimeoutMinutes, Direct: input.Direct,
	})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}

func (h *K8sHandler) SetBuildRegistry(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sBuildRegistryInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	status, err := h.service.SetRegistry(c.Request.Context(), actor, c.Param("clusterId"), input.Install)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "registry": status})
}

// BuildLog streams a build's log as server-sent events, like the container
// log stream: {"lines": [...]} batches, then {"end": true}.
func (h *K8sHandler) BuildLog(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if actor.Role != k8s.RoleAdmin {
		writeK8sError(c, k8s.ErrDenied)
		return
	}
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	send := func(event any) bool {
		data, _ := json.Marshal(event)
		if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", data); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	_, _ = fmt.Fprint(c.Writer, ": connected\n\n")
	if flusher != nil {
		flusher.Flush()
	}
	lines := make(chan string, 1024)
	failed := make(chan error, 1)
	go func() {
		defer close(lines)
		failed <- h.service.BuildLog(c.Request.Context(), actor, c.Param("clusterId"), c.Param("buildId"), func(line string) bool {
			select {
			case lines <- line:
				return true
			case <-c.Request.Context().Done():
				return false
			}
		})
	}()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	var batch []string
	flush := func() bool {
		if len(batch) == 0 {
			return true
		}
		event := gin.H{"lines": batch}
		batch = nil
		return send(event)
	}
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case line, open := <-lines:
			if !open {
				flush()
				if err := <-failed; err != nil {
					send(gin.H{"error": err.Error()})
				}
				send(gin.H{"end": true})
				return
			}
			batch = append(batch, line)
			if len(batch) >= 500 && !flush() {
				return
			}
		case <-ticker.C:
			if !flush() {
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

// ---- K8s blueprints ----

func (h *K8sHandler) K8sBlueprints(c *gin.Context) {
	if _, ok := h.actor(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "blueprints": k8sBlueprints.List()})
}

func (h *K8sHandler) blueprintEnv(c *gin.Context, clusterID string) blueprint.K8sEnv {
	actor, _ := actorFromContext(c)
	return blueprint.K8sEnv{
		ClusterID: clusterID,
		Issuer:    h.service.ReadyIssuer(c.Request.Context(), actor, clusterID),
		Convert: func(app, namespace string, mirror bool) ([]map[string]any, []blueprint.Text, []blueprint.Text) {
			compose, ok := market.ComposeAppByID(app)
			if !ok {
				return nil, nil, []blueprint.Text{blueprint.T("市场里没有这个应用："+app, "No such market app: "+app)}
			}
			result := k8s.ConvertApp(compose, namespace, mirror, nil)
			notes, problems := []blueprint.Text{}, []blueprint.Text{}
			for _, note := range result.Notes {
				notes = append(notes, blueprint.T(note.Zh, note.En))
			}
			for _, problem := range result.Problems {
				problems = append(problems, blueprint.T(problem.Zh, problem.En))
			}
			return result.Objects(), notes, problems
		},
	}
}

func blueprintValues(raw map[string]any) blueprint.Values {
	return values(raw)
}

func (h *K8sHandler) k8sBlueprintError(c *gin.Context, err error) {
	var invalid blueprint.InvalidError
	switch {
	case errors.As(err, &invalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": invalid.Error(), "problems": invalid.Problems})
	case errors.Is(err, blueprint.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "没有这份蓝图"})
	default:
		writeChangeError(c, err, nil)
	}
}

func (h *K8sHandler) PlanK8sBlueprint(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sBlueprintInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	item, err := k8sBlueprints.Get(c.Param("blueprintId"))
	if err != nil {
		h.k8sBlueprintError(c, err)
		return
	}
	clusterID := c.Param("clusterId")
	if _, err := h.service.Cluster(c.Request.Context(), actor, clusterID); err != nil {
		writeK8sError(c, err)
		return
	}
	layout, err := item.Plan(blueprintValues(input.Values), h.blueprintEnv(c, clusterID))
	if err != nil {
		h.k8sBlueprintError(c, err)
		return
	}
	plan, err := h.service.Plan(c.Request.Context(), actor, clusterID, layout.Objects)
	if err != nil {
		h.k8sBlueprintError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "blueprint": layout, "plan": plan})
}

func (h *K8sHandler) ApplyK8sBlueprint(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sBlueprintApplyInput
	if err := c.ShouldBindJSON(&input); err != nil || len(input.Objects) == 0 || input.Digest == "" {
		badRequest(c, "invalid request")
		return
	}
	item, err := k8sBlueprints.Get(c.Param("blueprintId"))
	if err != nil {
		h.k8sBlueprintError(c, err)
		return
	}
	clusterID := c.Param("clusterId")
	env := h.blueprintEnv(c, clusterID)
	layout, err := item.Plan(blueprintValues(input.Values), env)
	if err != nil {
		h.k8sBlueprintError(c, err)
		return
	}
	// The confirmed objects are the previewed ones (the digest proves it);
	// they must also be exactly the objects this blueprint makes.
	if !reflect.DeepEqual(blueprint.Identities(layout.Objects), blueprint.Identities(input.Objects)) {
		badRequest(c, "the objects are not the ones this blueprint makes")
		return
	}
	results, err := h.service.Apply(c.Request.Context(), actor, clusterID, k8s.ApplyInput{
		Objects: input.Objects, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver, Action: "k8s.blueprint." + item.ID,
	})
	if err != nil {
		writeChangeError(c, err, results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results, "sheet": item.Sheet(layout.Values, env)})
}
