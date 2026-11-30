package dockerbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

// imageUpdates checks every tagged local image against its registry, four
// at a time, at most 40 images.
func (h *handler) imageUpdates(ctx context.Context) protocol.DockerResponse {
	output, err := h.runner.Run(ctx, "images", "--format", "{{.Repository}}:{{.Tag}}|{{.ID}}")
	if err != nil {
		return protocol.DockerResponse{Error: "cannot list the images"}
	}
	content, _ := os.ReadFile(daemonConfigPath)
	mirrors := dockerpolicy.ConfiguredMirrors(content)
	ask := h.registryDigest
	if ask == nil {
		ask = dockerAPIDigest
	}
	results := []ImageUpdate{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		name, id, _ := strings.Cut(strings.TrimSpace(line), "|")
		if name == "" || strings.Contains(name, "<none>") || len(results) >= 40 {
			continue
		}
		results = append(results, ImageUpdate{Image: name, ID: id})
	}
	var wait sync.WaitGroup
	limit := make(chan struct{}, 4)
	for index := range results {
		wait.Add(1)
		go func(item *ImageUpdate) {
			defer wait.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			ref, ok := parseImageRef(item.Image)
			if !ok {
				item.Error = "pinned or local image"
				return
			}
			digests, err := h.runner.Run(ctx, "image", "inspect", "--format", "{{json .RepoDigests}}", item.Image)
			var local []string
			if err != nil || json.Unmarshal([]byte(strings.TrimSpace(digests)), &local) != nil || len(local) == 0 {
				item.Error = "built locally, not pulled from a registry"
				return
			}
			checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			remote, err := remoteDigest(checkCtx, ask, ref, append(pulledFrom(ref, local), mirrors...))
			if err != nil {
				item.Error = err.Error()
				return
			}
			item.Remote, item.Update = remote, !hasDigest(local, remote)
		}(&results[index])
	}
	wait.Wait()
	data, _ := json.Marshal(results)
	return protocol.DockerResponse{Success: true, Output: string(data)}
}

// updateContainer pulls the container's image again and, when it changed,
// recreates the container with the same settings on it. The old container
// stays stopped as "<name>-before-update"; if the new one does not keep
// running, it is removed and the old one comes back.
func (h *handler) updateContainer(ctx context.Context, id string) protocol.DockerResponse {
	fail := func(message string) protocol.DockerResponse {
		fmt.Fprintf(os.Stderr, "Docker broker container update %s failed: %s\n", id, message)
		return protocol.DockerResponse{Error: message}
	}
	raw, err := h.runner.Run(ctx, "inspect", "--format", "{{json .}}", id)
	if err != nil {
		return fail("cannot read the container")
	}
	var old containerInspect
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &old); err != nil || old.Config == nil {
		return fail("cannot read the container")
	}
	labels, _ := old.Config["Labels"].(map[string]any)
	if project, _ := labels["com.docker.compose.project"].(string); project != "" {
		return fail("this container belongs to the Compose project " + project + "; update it there (pull, then up)")
	}
	image, _ := old.Config["Image"].(string)
	if _, ok := parseImageRef(image); !ok {
		return fail("the container was created from a pinned image or an image ID; there is nothing to update to")
	}
	name := strings.TrimPrefix(old.Name, "/")
	if pulled := h.pullImage(ctx, image); !pulled.Success {
		return pulled
	}
	newID, err := h.runner.Run(ctx, "image", "inspect", "--format", "{{.Id}}", image)
	if err != nil {
		return fail("the pulled image cannot be read")
	}
	if strings.TrimSpace(newID) == old.Image {
		return protocol.DockerResponse{Success: true, Output: "already up to date"}
	}
	imageRaw, err := h.runner.Run(ctx, "image", "inspect", "--format", "{{json .Config}}", old.Image)
	imageConfig := map[string]any{}
	if err == nil {
		_ = json.Unmarshal([]byte(strings.TrimSpace(imageRaw)), &imageConfig)
	}
	body, networks, err := createBody(old, imageConfig, image)
	if err != nil {
		return fail("cannot prepare the new container")
	}
	backup := name + "-before-update"
	if running, err := h.runner.Run(ctx, "inspect", "--format", "{{.State.Running}}", backup); err == nil {
		if strings.TrimSpace(running) == "true" {
			return fail(backup + " is running; stop or remove it first")
		}
		if _, err := h.requireOperableContainer(ctx, backup); err != nil {
			return fail("cannot remove the protected " + backup)
		}
		if _, err := h.runner.Run(ctx, "rm", backup); err != nil {
			return fail("cannot remove the earlier " + backup)
		}
	}
	if old.State.Running {
		if _, err := h.runner.Run(ctx, "stop", "-t", "30", id); err != nil {
			return fail("cannot stop the container")
		}
	}
	restore := func() {
		_, _ = h.runner.Run(context.Background(), "rename", id, name)
		if old.State.Running {
			_, _ = h.runner.Run(context.Background(), "start", id)
		}
	}
	if _, err := h.runner.Run(ctx, "rename", id, backup); err != nil {
		restore()
		return fail("cannot rename the container")
	}
	create := h.createContainer
	if create == nil {
		create = dockerAPICreate
	}
	created, err := create(ctx, name, body)
	if err != nil {
		restore()
		return fail("creating the new container failed: " + err.Error())
	}
	discard := func() {
		_, _ = h.runner.Run(context.Background(), "rm", "-f", created)
		restore()
	}
	for _, network := range networks {
		if _, err := h.runner.Run(ctx, "network", "connect", network, created); err != nil {
			discard()
			return fail("cannot connect the new container to " + network)
		}
	}
	if old.State.Running {
		if _, err := h.runner.Run(ctx, "start", created); err != nil {
			discard()
			return fail("the new container did not start; the old one is back")
		}
		settle := h.settle
		if settle == 0 {
			settle = 10 * time.Second
		}
		select {
		case <-time.After(settle):
		case <-ctx.Done():
		}
		state, _ := h.runner.Run(ctx, "inspect", "--format", "{{.State.Running}}|{{.RestartCount}}", created)
		if strings.TrimSpace(state) != "true|0" {
			logs, _ := h.runner.Run(context.Background(), "logs", "--tail", "20", created)
			discard()
			return fail("the new container stopped right after starting; the old one is back. Its last log lines:\n" + boundBrokerOutput(logs))
		}
	}
	return protocol.DockerResponse{Success: true, Output: "updated; the previous container is kept stopped as " + backup}
}

var dockerAPI = &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/docker.sock")
}}}

// dockerAPIDigest has the Docker daemon ask the image's registry for the
// digest of its tag. The broker's service has no network of its own.
func dockerAPIDigest(ctx context.Context, image string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/distribution/"+image+"/json", nil)
	if err != nil {
		return "", err
	}
	response, err := dockerAPI.Do(request)
	if err != nil {
		return "", errors.New("the registry did not answer in time")
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	var answer struct {
		Descriptor struct {
			Digest string `json:"digest"`
		}
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &answer)
	if response.StatusCode == http.StatusOK {
		return answer.Descriptor.Digest, nil
	}
	if answer.Message == "" || answer.Message == "page not found" {
		return "", errors.New("the registry could not be asked (Docker 17.06 or newer is needed)")
	}
	if message := []rune(answer.Message); len(message) > 300 {
		answer.Message = string(message[:300])
	}
	return "", errors.New(answer.Message)
}

// dockerAPICreate creates a container through the Docker Engine API: the
// CLI cannot take a full configuration.
func dockerAPICreate(ctx context.Context, name string, body []byte) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/containers/create?name="+url.QueryEscape(name), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := dockerAPI.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	var answer struct {
		ID      string `json:"Id"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &answer)
	if response.StatusCode != http.StatusCreated || !containerIDPattern.MatchString(answer.ID) {
		if answer.Message == "" {
			answer.Message = response.Status
		}
		return "", errors.New(answer.Message)
	}
	return answer.ID, nil
}
