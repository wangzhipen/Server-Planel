package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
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
	group.POST(generated.GinPath("k8s.clusters.certificates.renew"), handler.RenewCertificates)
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

func (h *K8sHandler) RenewCertificates(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.RenewCertificates(c.Request.Context(), actor, c.Param("clusterId")); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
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

// maxWatchStreams bounds one multiplexed watch connection.
const maxWatchStreams = 32

// Watch streams list changes as server-sent events. The browser's
// EventSource reconnects on its own; every connection starts with a RESET.
//
// With streams=resource:namespace,... one connection carries several lists,
// each event tagged with its stream: the panel runs over HTTP/1.1, where a
// browser opens at most six connections to it, and one connection per list
// left no room for ordinary requests. A stream the user may not watch gets
// a STATUS event instead of failing the connection.
func (h *K8sHandler) Watch(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var events <-chan k8s.Event
	var cancel func()
	if streams := c.Query("streams"); streams != "" {
		events, cancel = h.subscribeStreams(c, actor, strings.Split(streams, ","))
	} else {
		var err error
		events, cancel, err = h.service.Subscribe(c.Request.Context(), actor, c.Param("clusterId"), c.Query("resource"), c.Query("namespace"))
		if err != nil {
			writeK8sError(c, err)
			return
		}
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

// subscribeStreams subscribes every "resource:namespace" stream (checked in
// parallel: each permission check may be a round trip to the cluster) and
// merges them into one channel. The merged channel closes when any stream
// closes (a slow subscriber): the browser then reconnects and gets fresh
// RESETs for all of them.
func (h *K8sHandler) subscribeStreams(c *gin.Context, actor hosts.User, names []string) (<-chan k8s.Event, func()) {
	seen := map[string]bool{}
	var streams []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] && len(streams) < maxWatchStreams {
			seen[name] = true
			streams = append(streams, name)
		}
	}
	type subscription struct {
		events <-chan k8s.Event
		cancel func()
		err    error
	}
	subscriptions := make([]subscription, len(streams))
	var wait sync.WaitGroup
	for index, name := range streams {
		wait.Add(1)
		go func(index int, name string) {
			defer wait.Done()
			resource, namespace, _ := strings.Cut(name, ":")
			events, cancel, err := h.service.Subscribe(c.Request.Context(), actor, c.Param("clusterId"), resource, namespace)
			subscriptions[index] = subscription{events, cancel, err}
		}(index, name)
	}
	wait.Wait()

	out := make(chan k8s.Event, 256)
	done := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done) }) }
	var forwarders sync.WaitGroup
	for index, sub := range subscriptions {
		stream := streams[index]
		if sub.err != nil {
			out <- k8s.Event{Stream: stream, Type: "STATUS", Message: sub.err.Error()}
			continue
		}
		forwarders.Add(1)
		go func(events <-chan k8s.Event) {
			defer forwarders.Done()
			for {
				select {
				case <-done:
					return
				case event, open := <-events:
					if !open {
						stop()
						return
					}
					event.Stream = stream
					select {
					case out <- event:
					case <-done:
						return
					}
				}
			}
		}(sub.events)
	}
	go func() {
		<-done
		forwarders.Wait()
		close(out)
	}()
	// Nothing to forward (every stream refused): keep the connection open so
	// the browser does not reconnect in a loop; the STATUS events explain.
	return out, func() {
		stop()
		for _, sub := range subscriptions {
			if sub.cancel != nil {
				sub.cancel()
			}
		}
	}
}

func RegisterK8sChangeRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.POST(generated.GinPath("k8s.plan"), handler.Plan)
	group.POST(generated.GinPath("k8s.apply"), handler.Apply)
	group.POST(generated.GinPath("k8s.action"), handler.Action)
	group.POST(generated.GinPath("k8s.delete"), handler.DeleteObject)
	group.GET(generated.GinPath("k8s.history"), handler.History)
	group.GET(generated.GinPath("k8s.storage"), handler.Storage)
	group.POST(generated.GinPath("k8s.unlock"), handler.Unlock)
	group.POST(generated.GinPath("k8s.yaml"), handler.YAML)
}

// changeObjects reads the submitted objects, from YAML when given.
func changeObjects(input generated.V8K8sChangeInput) ([]map[string]any, error) {
	if strings.TrimSpace(input.Yaml) != "" {
		return k8s.ParseYAML(input.Yaml)
	}
	if len(input.Objects) == 0 {
		return nil, fmt.Errorf("%w: objects or yaml is required", k8s.ErrInvalid)
	}
	return input.Objects, nil
}

func (h *K8sHandler) Plan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sChangeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	objects, err := changeObjects(input)
	if err == nil {
		var plan k8s.Plan
		plan, err = h.service.Plan(c.Request.Context(), actor, c.Param("clusterId"), objects)
		if err == nil {
			// The objects come back so a YAML submission can be applied
			// exactly as it was previewed.
			c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan, "objects": objects})
			return
		}
	}
	writeK8sError(c, err)
}

func (h *K8sHandler) Apply(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sChangeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	objects, err := changeObjects(input)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	if input.Digest == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "preview the change first (digest is required)"})
		return
	}
	results, err := h.service.Apply(c.Request.Context(), actor, c.Param("clusterId"), k8s.ApplyInput{Objects: objects, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver})
	if err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, k8s.ErrConflict):
			status = http.StatusConflict
		case errors.Is(err, k8s.ErrDenied):
			status = http.StatusForbidden
		case errors.Is(err, k8s.ErrInvalid):
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error(), "results": results})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) Action(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sActionInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	// Draining evicts pods rather than writing an object: there is no
	// patch to preview, the page confirms the pod list instead.
	// Running a CronJob now creates a new Job; the policy check runs
	// server-side and there is nothing to compare, so no preview either.
	if input.Action == "trigger" {
		if input.Resource != "cronjobs" {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "only CronJobs can be triggered"})
			return
		}
		job, err := h.service.Trigger(c.Request.Context(), actor, c.Param("clusterId"), input.Namespace, input.Name)
		if err != nil {
			writeK8sError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "job": job})
		return
	}
	if input.Action == "drain" {
		if input.Resource != "nodes" {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "only nodes can be drained"})
			return
		}
		result, err := h.service.Drain(c.Request.Context(), actor, c.Param("clusterId"), input.Name)
		if err != nil {
			writeK8sError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "drain": result})
		return
	}
	if !input.Preview && input.Digest == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "preview the change first (digest is required)"})
		return
	}
	result, err := h.service.Act(c.Request.Context(), actor, c.Param("clusterId"), k8s.ActionInput{
		Target: k8s.Target{Resource: input.Resource, Namespace: input.Namespace, Name: input.Name}, Action: input.Action,
		Replicas: input.Replicas, Container: input.Container, Image: strings.TrimSpace(input.Image), Revision: int64(input.Revision),
		Preview: input.Preview, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver,
	})
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, k8s.ErrConflict) {
			status = http.StatusConflict
		} else if errors.Is(err, k8s.ErrDenied) {
			status = http.StatusForbidden
		} else if errors.Is(err, k8s.ErrInvalid) || errors.Is(err, k8s.ErrNotFound) {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error(), "results": result.Results})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": result.Plan, "results": result.Results})
}

func (h *K8sHandler) DeleteObject(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sDeleteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if err := h.service.Delete(c.Request.Context(), actor, c.Param("clusterId"), k8s.Target{Resource: input.Resource, Namespace: input.Namespace, Name: input.Name}, k8s.DeleteConfirm{DataLoss: input.ConfirmDataLoss, Name: input.ConfirmName}); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) History(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	target := k8s.Target{Resource: c.Query("resource"), Namespace: c.Query("namespace"), Name: c.Query("name")}
	revisions, err := h.service.History(c.Request.Context(), actor, c.Param("clusterId"), target)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	changes, _ := h.service.Changes(c.Request.Context(), actor, c.Param("clusterId"), target)
	c.JSON(http.StatusOK, gin.H{"success": true, "revisions": revisions, "changes": changes})
}

func (h *K8sHandler) Storage(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	storage, err := h.service.Storage(c.Request.Context(), actor, c.Param("clusterId"), c.Query("refresh") == "1", c.Query("measure") == "1")
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "storage": storage})
}

func (h *K8sHandler) Unlock(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sUnlockInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	until, err := h.service.UnlockNamespace(c.Request.Context(), actor, c.Param("clusterId"), input.Namespace, time.Duration(input.Minutes)*time.Minute)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "until": until.Format(time.RFC3339)})
}

// YAML converts between YAML and objects for the editor (no cluster access).
func (h *K8sHandler) YAML(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	var input generated.V8K8sYAMLInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if strings.TrimSpace(input.Yaml) != "" {
		objects, err := k8s.ParseYAML(input.Yaml)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "objects": objects})
		return
	}
	if len(input.Objects) > 50 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "too many objects"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "yaml": k8s.RenderYAML(input.Objects)})
}

func RegisterK8sStreamRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.logs"), handler.Logs)
	group.GET(generated.GinPath("k8s.files.list"), handler.Files)
	group.GET(generated.GinPath("k8s.files.download"), handler.FileDownload)
	group.POST(generated.GinPath("k8s.files.upload"), handler.FileUpload)
	group.POST(generated.GinPath("k8s.files.delete"), handler.FileDelete)
}

// logRateLimit and logDownloadRate cap how fast a log is read from the
// cluster, so a chatty container or a large download cannot fill the Agent
// channel shared with terminals and file transfers.
const (
	logRateLimit    = 256 << 10
	logDownloadRate = 1 << 20
)

// Logs streams a container log as server-sent events (one event per batch
// of lines), or as a plain-text download with download=1.
func (h *K8sHandler) Logs(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	tail, _ := strconv.Atoi(c.DefaultQuery("tail", "500"))
	download := c.Query("download") == "1"
	options := k8s.LogOptions{
		Namespace: c.Query("namespace"), Pod: c.Query("pod"), Container: c.Query("container"),
		Previous: c.Query("previous") == "1", Timestamps: c.Query("timestamps") == "1",
		Follow: c.Query("follow") == "1" && !download, TailLines: tail,
	}
	if download {
		options.TailLines, options.LimitBytes = 0, 50<<20
	}
	body, err := h.service.Logs(c.Request.Context(), actor, c.Param("clusterId"), options)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	defer body.Close()
	rate := logRateLimit
	if download {
		rate = logDownloadRate
	}
	body = k8s.Throttle(body, rate)
	if download {
		name := strings.NewReplacer("/", "_", "\\", "_", "\"", "_").Replace(options.Pod + "-" + options.Container)
		c.Header("Content-Type", "text/plain; charset=utf-8")
		c.Header("Content-Disposition", `attachment; filename="`+name+`.log"`)
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, body)
		return
	}
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	// Open the stream at once: a quiet container has no line to send, and
	// the page would otherwise keep showing "connecting".
	_, _ = fmt.Fprint(c.Writer, ": connected\n\n")
	if flusher != nil {
		flusher.Flush()
	}
	lines := make(chan string, 1024)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 64<<10), 256<<10)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-c.Request.Context().Done():
				return
			}
		}
	}()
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
	ticker := time.NewTicker(150 * time.Millisecond)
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

func RegisterK8sMonitoringRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.monitoring.status"), handler.MonitorStatus)
	group.GET(generated.GinPath("k8s.monitoring.preflight"), handler.MonitorPreflight)
	group.POST(generated.GinPath("k8s.monitoring.plan"), handler.MonitorPlan)
	group.POST(generated.GinPath("k8s.monitoring.apply"), handler.MonitorApply)
	group.POST(generated.GinPath("k8s.monitoring.connect"), handler.MonitorConnect)
	group.POST(generated.GinPath("k8s.monitoring.refresh"), handler.MonitorRefresh)
	group.DELETE(generated.GinPath("k8s.monitoring.remove"), handler.MonitorRemove)
	group.GET(generated.GinPath("k8s.monitoring.query"), handler.MonitorQuery)
	group.PUT(generated.GinPath("k8s.monitoring.rule"), handler.MonitorRule)
	group.GET(generated.GinPath("k8s.monitoring.grafana"), handler.MonitorGrafana)
}

func (h *K8sHandler) MonitorStatus(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	status, err := h.service.MonitorStatus(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "status": status})
}

func (h *K8sHandler) MonitorPreflight(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	preflight, err := h.service.MonitorPreflight(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "preflight": preflight})
}

func (h *K8sHandler) MonitorPlan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sMonitoringDeploy
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	plan, _, err := h.service.MonitorPlan(c.Request.Context(), actor, c.Param("clusterId"), input.Tier)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *K8sHandler) MonitorApply(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sMonitoringDeploy
	if err := c.ShouldBindJSON(&input); err != nil || input.Digest == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "preview the deployment first"})
		return
	}
	results, err := h.service.MonitorApply(c.Request.Context(), actor, c.Param("clusterId"), input.Tier, k8s.ApplyInput{Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver})
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, k8s.ErrInvalid) {
			status = http.StatusBadRequest
		} else if errors.Is(err, k8s.ErrDenied) {
			status = http.StatusForbidden
		} else if errors.Is(err, k8s.ErrConflict) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error(), "results": results})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) MonitorConnect(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sMonitoringConnect
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if _, err := h.service.ConnectPrometheus(c.Request.Context(), actor, c.Param("clusterId"), input.Namespace, input.Service, input.Port); err != nil {
		writeK8sError(c, err)
		return
	}
	h.MonitorStatus(c)
}

// MonitorRefresh brings a deployed stack's scrape configuration and
// permissions up to date (history is kept on a persistent volume).
func (h *K8sHandler) MonitorRefresh(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.MonitorRefresh(c.Request.Context(), actor, c.Param("clusterId")); err != nil {
		writeK8sError(c, err)
		return
	}
	h.MonitorStatus(c)
}

func (h *K8sHandler) MonitorRemove(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.RemoveMonitoring(c.Request.Context(), actor, c.Param("clusterId")); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) MonitorQuery(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	params := map[string]string{}
	for _, key := range []string{"node", "namespace", "workload", "pod", "claim"} {
		if value := c.Query(key); value != "" {
			params[key] = value
		}
	}
	charts, err := h.service.MonitorQuery(c.Request.Context(), actor, c.Param("clusterId"), c.Query("template"), c.DefaultQuery("range", "1h"), params)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "charts": charts})
}

func (h *K8sHandler) MonitorRule(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sMonitoringRule
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if err := h.service.SetRule(c.Request.Context(), actor, c.Param("clusterId"), input.Code, k8s.RuleSetting{Enabled: input.Enabled, Threshold: float64(input.Threshold)}); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) MonitorGrafana(c *gin.Context) {
	if _, ok := h.actor(c); !ok {
		return
	}
	data, err := k8s.GrafanaDashboard(c.Query("template"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	var dashboard any
	_ = json.Unmarshal(data, &dashboard)
	c.JSON(http.StatusOK, gin.H{"success": true, "dashboard": dashboard})
}
