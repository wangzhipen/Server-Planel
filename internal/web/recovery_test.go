package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	dockerruntime "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
)

func TestParseCronEntry(t *testing.T) {
	crontab := "# other\n*/5 * * * * echo a # panel:job2\n# 0 3 * * * tar czf /b/x-$(date +\\%F).tgz /srv # panel:job disabled\n@reboot run # panel:boot\n"
	line, ok := cronEntry(crontab, "job")
	if !ok || !strings.HasSuffix(line, "disabled") {
		t.Fatalf("entry = %q, %v (must not match job2)", line, ok)
	}
	schedule, command, disabled, err := parseCronEntry(line, "job")
	if err != nil || schedule != "0 3 * * *" || command != "tar czf /b/x-$(date +%F).tgz /srv" || !disabled {
		t.Fatalf("parsed %q %q %v %v", schedule, command, disabled, err)
	}
	line, _ = cronEntry(crontab, "boot")
	if schedule, command, _, err = parseCronEntry(line, "boot"); err != nil || schedule != "@reboot" || command != "run" {
		t.Fatalf("@reboot parsed %q %q %v", schedule, command, err)
	}
	if _, ok := cronEntry(crontab, "jo"); ok {
		t.Fatal("a prefix matched another job")
	}
}

func TestCreateProfileFromInspect(t *testing.T) {
	container, err := parseInspect(`[{"Name":"/web","Config":{"Image":"nginx:1.27","Env":["A=1"],"Cmd":["nginx","-g","daemon off;"]},
		"HostConfig":{"Binds":["data:/usr/share/nginx/html"],"RestartPolicy":{"Name":"unless-stopped"},
		"PortBindings":{"80/tcp":[{"HostIp":"","HostPort":"8080"},{"HostIp":"::","HostPort":"8080"}],"443/tcp":[{"HostIp":"127.0.0.1","HostPort":"8443"}]},
		"NanoCpus":500000000,"Memory":268435456}}]`)
	if err != nil {
		t.Fatal(err)
	}
	request := createProfile(container)
	if request.ContainerName != "web" || request.ImageRef != "nginx:1.27" || request.RestartPolicy != "unless-stopped" || request.CPUMilli != 500 || request.MemoryMiB != 256 {
		t.Fatalf("profile = %+v", request)
	}
	if strings.Join(request.Ports, ",") != "127.0.0.1:8443:443/tcp,8080:80/tcp" {
		t.Fatalf("ports = %v", request.Ports)
	}
	if _, err := parseInspect(`{}`); err == nil {
		t.Fatal("an empty inspect must fail")
	}
}

func TestSideProjectName(t *testing.T) {
	at := time.Date(2026, 11, 17, 9, 8, 7, 0, time.UTC)
	if got := sideProject("shop", at); got != "shop-r1117090807" {
		t.Fatalf("side = %q", got)
	}
	long := sideProject(strings.Repeat("a", 30), at)
	if len(long) > 32 || !strings.HasSuffix(long, "-r1117090807") {
		t.Fatalf("long side = %q", long)
	}
}

func TestRefusalWriterAnswers409(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	ctx, refusal := recovery.WithRefusal(httptest.NewRequest(http.MethodDelete, "/x", nil).Context())
	_ = ctx
	c.Writer = &refusalWriter{ResponseWriter: c.Writer, refusal: refusal}
	refusal.Err = &recovery.UnprotectedError{Kind: recovery.KindVolume, Object: "data", Size: 5 << 30, Limit: 2 << 30, Reason: "item_limit"}
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "internal"})
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), `"code":"recovery_unprotected"`) || strings.Contains(recorder.Body.String(), "internal") {
		t.Fatalf("got %d %s", recorder.Code, recorder.Body.String())
	}
	plain := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(plain)
	c2.Writer = &refusalWriter{ResponseWriter: c2.Writer, refusal: &recovery.Refusal{}}
	c2.JSON(http.StatusOK, gin.H{"success": true})
	if plain.Code != http.StatusOK {
		t.Fatalf("no refusal: got %d", plain.Code)
	}
}

func TestRecoveryRouteKeysExist(t *testing.T) {
	guards := recoveryRouteGuards(&Services{})
	for key := range guards {
		if key == "" || !strings.Contains(key, " /api/v8/") {
			t.Fatalf("guard on an unknown route: %q", key)
		}
	}
	if len(guards) != len(panelObjects)+len(listItems)+5 {
		t.Fatalf("%d guards, want %d", len(guards), len(panelObjects)+len(listItems)+5)
	}
}

// The recycle bin reads a container through every Docker path (Agent, root
// broker, SSH) as SanitizeRecoveryInspect leaves it; the plain inspect's
// summary was never enough, so no container delete ever kept a point.
func TestCreateProfileFromRecoveryInspect(t *testing.T) {
	raw := `{"Id":"69e436d27429aa","Name":"/e2e","State":{"Status":"exited"},"NetworkSettings":{"IPAddress":"172.17.0.2"},
		"Config":{"Image":"busybox:1.36","Env":["PATH=/bin","TOKEN=x"],"Cmd":["sleep","600"],"Labels":{"a":"b"}},
		"HostConfig":{"Binds":null,"RestartPolicy":{"Name":"no"},"Memory":67108864}}`
	output := dockerruntime.SanitizeRecoveryInspect(raw)
	if output == "" || strings.Contains(output, "172.17.0.2") || strings.Contains(output, "exited") {
		t.Fatalf("sanitized = %s", output)
	}
	container, err := parseInspect(output)
	if err != nil {
		t.Fatal(err)
	}
	request := createProfile(container)
	if request.ContainerName != "e2e" || request.ImageRef != "busybox:1.36" || request.MemoryMiB != 64 || request.RestartPolicy != "" ||
		strings.Join(request.Command, " ") != "sleep 600" || len(request.Env) != 2 {
		t.Fatalf("profile = %+v", request)
	}
	if _, err := parseInspect(dockerruntime.SanitizeInspect(raw)); err == nil {
		t.Fatal("the plain inspect summary unexpectedly carries a create profile")
	}
	if dockerruntime.SanitizeRecoveryInspect(`[]`) != "" || dockerruntime.SanitizeRecoveryInspect(`{"Id":"x"}`) != "" {
		t.Fatal("not one container must give nothing")
	}
}
