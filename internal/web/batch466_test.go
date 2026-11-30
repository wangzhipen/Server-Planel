package web

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type watchedDocker struct {
	snapshot core.Snapshot
	output   string
	checks   int
}

func (d *watchedDocker) Snapshot(context.Context, hosts.User, string) (core.Snapshot, error) {
	return d.snapshot, nil
}

func (d *watchedDocker) Action(_ context.Context, _ hosts.User, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if request.Action != "image_updates" {
		return protocol.DockerResponse{}, errors.New("unexpected " + request.Action)
	}
	d.checks++
	return protocol.DockerResponse{Success: true, Output: d.output}, nil
}

type watchedHosts struct{}

func (watchedHosts) AccessibleHosts(hosts.User) ([]hosts.Host, error) {
	return []hosts.Host{{ID: "h", Name: "web", Enabled: true}}, nil
}
func (watchedHosts) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "h"}, nil
}

func TestImageWatch(t *testing.T) {
	docker := &watchedDocker{output: `[{"image":"nginx:latest","id":"aaa","update":true},{"image":"redis:8","id":"eee","update":true},{"image":"unused:1","id":"ccc","update":true},{"image":"redis:7","id":"bbb","update":false}]`}
	docker.snapshot.Host.Running = true
	docker.snapshot.Containers = []core.Container{{Image: "nginx"}, {Image: "redis:7"}, {Image: "redis:8"}}
	docker.snapshot.Images = []core.Image{{Repository: "nginx", Tag: "latest", ImageID: "sha256:aaa"}, {Repository: "mirror.example.com/library/redis", Tag: "8, redis:8", ImageID: "eee"}, {Repository: "redis", Tag: "7", ImageID: "bbb"}, {Repository: "unused", Tag: "1", ImageID: "ccc"}}
	watch := &imageWatch{settings: beatStore{}, docker: docker, hosts: watchedHosts{}}
	ctx, now := context.Background(), time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	updates := func() int {
		results, err := watch.results(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(results["h"].Updates)
	}
	watch.tick(ctx, now)
	// One of them is a further name of an image pulled through a mirror.
	if docker.checks != 1 || updates() != 2 {
		t.Fatalf("%d checks, %d updates", docker.checks, updates())
	}
	watch.tick(ctx, now.Add(time.Hour))
	if docker.checks != 1 || updates() != 2 {
		t.Fatal("asked the registry again within the day")
	}
	// The registry does not answer the next day: what is known stays.
	docker.output = `[{"image":"nginx:latest","id":"aaa","update":false,"error":"timeout"}]`
	watch.tick(ctx, now.Add(25*time.Hour))
	if docker.checks != 2 || updates() != 1 {
		t.Fatalf("%d checks, %d updates", docker.checks, updates())
	}
	if results, _ := watch.results(ctx); len(results["h"].Unchecked) != 1 {
		t.Fatal("an image without an answer is not named")
	}
	// The container was updated: noticed without the registry.
	docker.snapshot.Images[0].ImageID = "ddd"
	watch.tick(ctx, now.Add(26*time.Hour))
	if docker.checks != 2 || updates() != 0 {
		t.Fatal("a finished update stayed")
	}
	_ = watch.settings.SetJSON(ctx, imageWatchKey, imageWatchSettings{})
	watch.tick(ctx, now.Add(80*time.Hour))
	if docker.checks != 2 {
		t.Fatal("checked while switched off")
	}
	_ = watch.settings.SetJSON(ctx, imageWatchKey, imageWatchSettings{Enabled: true})
	docker.snapshot.Host.Running = false
	watch.tick(ctx, now.Add(90*time.Hour))
	if docker.checks != 2 || !imageSignal(hosts.Host{ID: "h"}, nil).Resolved {
		t.Fatal("checked a host without Docker")
	}
}
