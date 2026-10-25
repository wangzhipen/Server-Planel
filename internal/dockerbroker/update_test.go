package dockerbroker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func TestRemoteDigestFollowsTheTokenChallenge(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "t1"})
		case r.Header.Get("Authorization") != "Bearer t1":
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+server.URL+`/token",service="registry",scope="repository:org/app:pull"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.Header().Set("Docker-Content-Digest", "sha256:new")
		}
	}))
	defer server.Close()
	ref := imageRef{Registry: strings.TrimPrefix(server.URL, "https://"), Repository: "org/app", Tag: "v1"}
	digest, err := remoteDigest(context.Background(), server.Client(), ref, nil)
	if err != nil || digest != "sha256:new" {
		t.Fatalf("digest=%q err=%v", digest, err)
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
