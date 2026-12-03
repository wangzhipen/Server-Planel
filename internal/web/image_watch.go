package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

const (
	imageWatchKey        = "docker.image_watch"
	imageWatchResultsKey = "docker.image_updates"
)

type imageWatchSettings struct {
	Enabled bool `json:"enabled"`
}

// imageWatchResult is what the last daily check of a host found: the images
// its containers use that have a newer version.
type imageWatchResult struct {
	CheckedAt time.Time                  `json:"checkedAt"`
	TriedAt   time.Time                  `json:"triedAt"`
	Error     string                     `json:"error,omitempty"`
	Updates   []dockerbroker.ImageUpdate `json:"updates"`
	// Unchecked are the images in use nobody answered for, with why.
	Unchecked []dockerbroker.ImageUpdate `json:"unchecked,omitempty"`
}

// imageWatch asks every Docker host once a day which images in use have a
// newer version and says so. It updates nothing.
type imageWatch struct {
	settings interface {
		GetJSON(context.Context, string, any) (bool, error)
		SetJSON(context.Context, string, any) error
	}
	docker interface {
		Snapshot(context.Context, hosts.User, string) (core.Snapshot, error)
		Action(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
	hosts interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	hub   *alerthub.Hub
	audit *audit.Service
}

var imageWatchUser = hosts.User{ID: "image-watch", Role: "admin"}

// imageWatchEvery is how often the watch runs: hourly, the first time ten
// minutes after start. PANEL_IMAGE_WATCH_EVERY (a Go duration, at least ten
// seconds) runs it more often; the end-to-end test on a real install
// (scripts/e2e) sets it so as not to wait an hour.
func imageWatchEvery(value string) (first, every time.Duration) {
	first, every = 10*time.Minute, time.Hour
	if d, err := time.ParseDuration(strings.TrimSpace(value)); err == nil && d >= 10*time.Second {
		every, first = d, min(first, d)
	}
	return first, every
}

func (w *imageWatch) run(stop <-chan struct{}) {
	first, every := imageWatchEvery(os.Getenv("PANEL_IMAGE_WATCH_EVERY"))
	timer := time.NewTimer(first)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Minute)
		w.tick(ctx, time.Now())
		cancel()
		timer.Reset(every)
	}
}

func (w *imageWatch) enabled(ctx context.Context) bool {
	value := imageWatchSettings{Enabled: true}
	_, _ = w.settings.GetJSON(ctx, imageWatchKey, &value)
	return value.Enabled
}

func (w *imageWatch) results(ctx context.Context) (map[string]imageWatchResult, error) {
	value := map[string]imageWatchResult{}
	_, err := w.settings.GetJSON(ctx, imageWatchResultsKey, &value)
	if value == nil {
		value = map[string]imageWatchResult{}
	}
	return value, err
}

// tick checks hosts whose last check is a day old; a host that failed is
// tried again after six hours. In between, hosts with updates are only asked
// what they run, so that an update made closes the alert within the hour.
func (w *imageWatch) tick(ctx context.Context, now time.Time) {
	items, err := w.hosts.AccessibleHosts(imageWatchUser)
	if err != nil {
		log.Printf("image watch: list hosts: %v", err)
		return
	}
	results, err := w.results(ctx)
	if err != nil {
		return
	}
	on := w.enabled(ctx)
	next := map[string]imageWatchResult{}
	for _, host := range items {
		result := results[host.ID]
		if !on {
			w.fire(ctx, host, nil)
			continue
		}
		if host.Enabled && ctx.Err() == nil {
			w.checkHost(ctx, host, &result, now)
		}
		if !result.TriedAt.IsZero() {
			next[host.ID] = result
		}
		w.fire(ctx, host, result.Updates)
	}
	if err = w.settings.SetJSON(context.WithoutCancel(ctx), imageWatchResultsKey, next); err != nil {
		log.Printf("image watch: %v", err)
	}
}

func (w *imageWatch) checkHost(ctx context.Context, host hosts.Host, result *imageWatchResult, now time.Time) {
	due := (now.Sub(result.CheckedAt) >= 24*time.Hour || len(result.Unchecked) > 0) && now.Sub(result.TriedAt) >= 6*time.Hour
	if !due && len(result.Updates) == 0 {
		return
	}
	hostCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	snapshot, err := w.docker.Snapshot(hostCtx, imageWatchUser, host.ID)
	if err != nil {
		return
	}
	if !snapshot.Host.Running {
		if due {
			// No Docker here: nothing to report until there is.
			*result = imageWatchResult{TriedAt: now}
		}
		return
	}
	if !due {
		result.Updates = stillOpen(result.Updates, snapshot)
		return
	}
	result.TriedAt = now
	response, err := w.docker.Action(hostCtx, imageWatchUser, host.ID, protocol.DockerRequest{Action: "image_updates"})
	var found []dockerbroker.ImageUpdate
	if err == nil && !response.Success {
		err = errors.New(response.Error)
	}
	if err == nil {
		err = json.Unmarshal([]byte(response.Output), &found)
	}
	if err != nil {
		result.Error = err.Error()
		return
	}
	result.CheckedAt, result.Error = now, ""
	result.Unchecked = unchecked(found, snapshot)
	result.Updates = mergeImageUpdates(result.Updates, found, snapshot)
}

// mergeImageUpdates keeps what was known of an image its registry did not
// answer for.
func mergeImageUpdates(before, found []dockerbroker.ImageUpdate, snapshot core.Snapshot) []dockerbroker.ImageUpdate {
	known := map[string]dockerbroker.ImageUpdate{}
	for _, item := range before {
		known[item.Image] = item
	}
	out := []dockerbroker.ImageUpdate{}
	for _, item := range found {
		if old, ok := known[item.Image]; item.Error != "" && ok && old.ID == item.ID {
			item = old
		}
		if item.Update {
			out = append(out, item)
		}
	}
	return stillOpen(out, snapshot)
}

// stillOpen keeps the updates of images a container uses and whose tag still
// points at the image that was checked.
func stillOpen(updates []dockerbroker.ImageUpdate, snapshot core.Snapshot) []dockerbroker.ImageUpdate {
	used, ids := map[string]bool{}, map[string]string{}
	for _, container := range snapshot.Containers {
		used[withTag(container.Image)] = true
	}
	for _, image := range snapshot.Images {
		for _, name := range imageNames(image) {
			ids[name] = shortImageID(image.ImageID)
		}
	}
	out := []dockerbroker.ImageUpdate{}
	for _, item := range updates {
		if used[item.Image] && ids[item.Image] == shortImageID(item.ID) {
			out = append(out, item)
		}
	}
	return out
}

// unchecked are the images in use that should have an answer and have none.
// One built here or pinned to a digest has no newer version to look for.
func unchecked(found []dockerbroker.ImageUpdate, snapshot core.Snapshot) []dockerbroker.ImageUpdate {
	used := map[string]bool{}
	for _, container := range snapshot.Containers {
		used[withTag(container.Image)] = true
	}
	out := []dockerbroker.ImageUpdate{}
	for _, item := range found {
		if item.Error != "" && used[item.Image] && item.Error != "pinned or local image" && item.Error != "built locally, not pulled from a registry" {
			out = append(out, item)
		}
	}
	return out
}

// imageNames are all names of an image: the snapshot keeps one row for each
// and lists its further names behind the tag (docker.mergeImageTags).
func imageNames(image core.Image) []string {
	names := strings.Split(image.Tag, ", ")
	names[0] = image.Repository + ":" + names[0]
	return names
}

func withTag(image string) string {
	image = strings.TrimSpace(image)
	if strings.LastIndex(image, ":") > strings.LastIndex(image, "/") {
		return image
	}
	return image + ":latest"
}

func shortImageID(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "sha256:")
	return id[:min(len(id), 12)]
}

func (w *imageWatch) fire(ctx context.Context, host hosts.Host, updates []dockerbroker.ImageUpdate) {
	if w.hub != nil {
		w.hub.Fire(ctx, imageSignal(host, updates))
	}
}

func imageSignal(host hosts.Host, updates []dockerbroker.ImageUpdate) alerthub.Signal {
	name := host.Name
	if name == "" {
		name = host.Address
	}
	names := make([]string, 0, len(updates))
	for _, item := range updates {
		names = append(names, item.Image)
	}
	sort.Strings(names)
	list := strings.Join(names[:min(len(names), 15)], ", ")
	if len(names) > 15 {
		list += " …"
	}
	return alerthub.Signal{
		Source: "security", Key: "docker-image-updates:" + host.ID, Level: "info", HostID: host.ID, NoAI: true, Resolved: len(updates) == 0,
		Title: fmt.Sprintf("主机 %s 的容器镜像有新版本 / Newer container images for host %s", name, name),
		Text:  stamped(fmt.Sprintf("%d 个正在使用的镜像有新版本：%s\n面板不会自动更新，可在 Docker 页更新容器；Compose 项目请在项目里重新拉取。\n%d images in use have a newer version. Nothing is updated automatically; update the containers on the Docker page, Compose projects in the project.", len(names), list, len(names))),
	}
}

func registerImageWatchRoutes(group *gin.RouterGroup, w *imageWatch) {
	group.GET(generated.GinPath("docker.imageWatch"), func(c *gin.Context) {
		if principal, host, ok := w.ready(c); ok {
			w.answer(c, principal, host.ID)
		}
	})
	group.PUT(generated.GinPath("docker.imageWatch.update"), func(c *gin.Context) {
		principal, host, ok := w.ready(c)
		if !ok {
			return
		}
		if principal.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
			return
		}
		var input imageWatchSettings
		if c.ShouldBindJSON(&input) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
			return
		}
		if err := w.settings.SetJSON(c.Request.Context(), imageWatchKey, input); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the setting could not be saved"})
			return
		}
		message := "off"
		if input.Enabled {
			message = "on"
		}
		audit.RecordBestEffort(c.Request.Context(), w.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "docker.image_watch.update", Target: "image updates", Outcome: "success", Message: message})
		w.answer(c, principal, host.ID)
	})
}

func (w *imageWatch) ready(c *gin.Context) (server.Principal, hosts.Host, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, hosts.Host{}, false
	}
	if w == nil || w.settings == nil || w.hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "image checks are unavailable"})
		return principal, hosts.Host{}, false
	}
	host, err := w.hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, c.Param("hostId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return principal, host, false
	}
	return principal, host, true
}

func (w *imageWatch) answer(c *gin.Context, principal server.Principal, hostID string) {
	results, err := w.results(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the image checks could not be read"})
		return
	}
	result := results[hostID]
	checked := ""
	if !result.CheckedAt.IsZero() {
		checked = result.CheckedAt.UTC().Format(time.RFC3339)
	}
	updates := result.Updates
	if updates == nil {
		updates = []dockerbroker.ImageUpdate{}
	}
	unanswered := result.Unchecked
	if unanswered == nil {
		unanswered = []dockerbroker.ImageUpdate{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "unchecked": unanswered, "enabled": w.enabled(c.Request.Context()), "canEdit": principal.Role == "admin", "checkedAt": checked, "error": result.Error, "updates": updates})
}
