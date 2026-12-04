package gitdeploy

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func runByID(t *testing.T, service *Service, appID, id string) Run {
	t.Helper()
	runs, _ := service.Runs(context.Background(), appID)
	for _, run := range runs {
		if run.ID == id {
			return run
		}
	}
	t.Fatalf("run %s not found", id)
	return Run{}
}

func TestStartResolvesSecretReferences(t *testing.T) {
	ctx := context.Background()
	scripts := make(chan string, 2)
	service := newService(func(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
		scripts <- script
		return "connecting with hunter22secret\n__RELEASE__ 20261108101010\n", 0, nil
	})
	app, _, err := service.Create(ctx, "u1", validApp())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveEnv(ctx, app.ID, "u1", "", []EnvInput{{Key: "DB_URL", Value: "secret://prod/../x#k"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad reference saved: %v", err)
	}
	if _, err := service.SaveEnv(ctx, app.ID, "u1", "", []EnvInput{{Key: "MODE", Value: "prod"}, {Key: "DB_URL", Value: "secret://prod/web#url"}}); err != nil {
		t.Fatal(err)
	}
	if masked := Mask([]EnvVar{{Key: "DB_PASSWORD", Value: "secret://prod/web#pw"}}); masked[0].Secret || masked[0].Value != "secret://prod/web#pw" {
		t.Fatalf("a reference was masked: %+v", masked)
	}

	// Without a secret manager the run fails before it touches the host.
	started, err := service.Start(ctx, app.ID, "manual", hosts.User{ID: "u1", Role: hosts.RoleAdmin}, "u1", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFinished(t, service, app.ID)
	run := runByID(t, service, app.ID, started.ID)
	if run.Status != "failed" || !strings.Contains(run.Error, "读取外部密钥失败") || len(scripts) != 0 {
		t.Fatalf("run = %+v, scripts = %d", run, len(scripts))
	}

	service.ResolveSecrets = func(_ context.Context, vars []EnvVar) ([]EnvVar, []string, error) {
		out := append([]EnvVar{}, vars...)
		for index := range out {
			if out[index].Value == "secret://prod/web#url" {
				out[index].Value = "hunter22secret"
			}
		}
		return out, []string{"hunter22secret"}, nil
	}
	started, err = service.Start(ctx, app.ID, "manual", hosts.User{ID: "u1", Role: hosts.RoleAdmin}, "u1", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFinished(t, service, app.ID)
	script := <-scripts
	encoded := regexp.MustCompile(`ENVB64='([A-Za-z0-9+/=]+)'`).FindStringSubmatch(script)
	if encoded == nil {
		t.Fatalf("no env in script")
	}
	env, _ := base64.StdEncoding.DecodeString(encoded[1])
	if !strings.Contains(string(env), "DB_URL='hunter22secret'") || strings.Contains(string(env), "secret://") {
		t.Fatalf("env = %s", env)
	}
	run = runByID(t, service, app.ID, started.ID)
	if run.Status != "success" || strings.Contains(run.Log, "hunter22secret") {
		t.Fatalf("run = %+v", run)
	}

	service.ResolveSecrets = func(context.Context, []EnvVar) ([]EnvVar, []string, error) {
		return nil, nil, errors.New("登录密钥库 prod 失败：HTTP 403")
	}
	started, err = service.Start(ctx, app.ID, "manual", hosts.User{ID: "u1", Role: hosts.RoleAdmin}, "u1", "")
	if err != nil {
		t.Fatal(err)
	}
	waitFinished(t, service, app.ID)
	run = runByID(t, service, app.ID, started.ID)
	if run.Status != "failed" || run.Error != "读取外部密钥失败：登录密钥库 prod 失败：HTTP 403" {
		t.Fatalf("run = %+v", run)
	}
}
