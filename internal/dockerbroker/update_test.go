package dockerbroker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseImageRef(t *testing.T) {
	cases := map[string]imageRef{
		"nginx":              {"docker.io", "library/nginx", "latest"},
		"nginx:1.27":         {"docker.io", "library/nginx", "1.27"},
		"user/app:2":         {"docker.io", "user/app", "2"},
		"ghcr.io/org/app:v1": {"ghcr.io", "org/app", "v1"},
		"localhost:5000/app": {"localhost:5000", "app", "latest"},
		"registry.cn-hangzhou.aliyuncs.com/a/b:x": {"registry.cn-hangzhou.aliyuncs.com", "a/b", "x"},
	}
	for input, want := range cases {
		if got, ok := parseImageRef(input); !ok || got != want {
			t.Fatalf("%s: %+v %v", input, got, ok)
		}
	}
	for _, pinned := range []string{"nginx@sha256:abc", "sha256:abc", ""} {
		if _, ok := parseImageRef(pinned); ok {
			t.Fatalf("%q should have no update", pinned)
		}
	}
	if !hasDigest([]string{"nginx@sha256:1", "docker.io/library/nginx@sha256:2"}, "sha256:2") || hasDigest([]string{"nginx@sha256:1"}, "sha256:2") {
		t.Fatal("digest comparison")
	}
}

// The service has no network: whoever asks the registry must be the daemon.
func TestRemoteDigestAsksTheMirrorsFirst(t *testing.T) {
	asked := []string{}
	ask := func(_ context.Context, name string) (string, error) {
		asked = append(asked, name)
		if strings.HasPrefix(name, "second.example.com/") {
			return "sha256:new", nil
		}
		return "", errors.New("refused")
	}
	hub := imageRef{Registry: "docker.io", Repository: "library/nginx", Tag: "1"}
	digest, err := remoteDigest(context.Background(), ask, hub, []string{"https://first.example.com/", "https://second.example.com"})
	if err != nil || digest != "sha256:new" || strings.Join(asked, " ") != "first.example.com/library/nginx:1 second.example.com/library/nginx:1" {
		t.Fatalf("digest=%q err=%v asked=%v", digest, err, asked)
	}
	asked = nil
	if _, err := remoteDigest(context.Background(), ask, imageRef{Registry: "ghcr.io", Repository: "a/b", Tag: "1"}, []string{"https://second.example.com"}); err == nil || strings.Join(asked, " ") != "ghcr.io/a/b:1" {
		t.Fatalf("err=%v asked=%v", err, asked)
	}
}

func TestCreateBodyKeepsSettingsAndDropsImageDefaults(t *testing.T) {
	var old containerInspect
	_ = json.Unmarshal([]byte(`{
		"Id": "abcdef1234567890", "Name": "/web", "Image": "sha256:old",
		"Config": {"Hostname": "abcdef123456", "Image": "nginx:1", "Env": ["PATH=/usr/bin", "NGINX_VERSION=1.0", "MODE=prod"], "Cmd": ["nginx", "-g", "daemon off;"], "Labels": {"maintainer": "x", "app": "web"}},
		"HostConfig": {"NetworkMode": "front", "Binds": ["/srv/web:/usr/share/nginx/html"], "RestartPolicy": {"Name": "always"}},
		"NetworkSettings": {"Networks": {"front": {"Aliases": ["abcdef123456", "web"]}, "back": {}}},
		"Mounts": [{"Type": "bind", "Destination": "/usr/share/nginx/html", "RW": true}, {"Type": "volume", "Name": "anon1", "Destination": "/var/cache", "RW": true}]
	}`), &old)
	imageConfig := map[string]any{}
	_ = json.Unmarshal([]byte(`{"Env": ["PATH=/usr/bin", "NGINX_VERSION=1.0"], "Cmd": ["nginx", "-g", "daemon off;"], "Labels": {"maintainer": "x"}}`), &imageConfig)
	data, extra, err := createBody(old, imageConfig, "nginx:1")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	text := string(data)
	if body["Hostname"] != nil || body["Cmd"] != nil || strings.Contains(text, "NGINX_VERSION") || !strings.Contains(text, "MODE=prod") || strings.Contains(text, "maintainer") {
		t.Fatalf("image defaults kept or settings lost: %s", text)
	}
	if !strings.Contains(text, "anon1:/var/cache") || !strings.Contains(text, `"always"`) || !strings.Contains(text, `"web"`) || strings.Contains(text, `"abcdef123456"`) {
		t.Fatalf("host settings: %s", text)
	}
	if len(extra) != 1 || extra[0] != "back" {
		t.Fatalf("extra networks %v", extra)
	}
}
