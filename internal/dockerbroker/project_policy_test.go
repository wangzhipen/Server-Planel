package dockerbroker

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestProjectsDoNotRequireAcceptanceNamesAndRemainUserScoped(t *testing.T) {
	a, err := ProjectRuntimeName("u1", "my-site")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := ProjectRuntimeName("u2", "my-site")
	if a == b {
		t.Fatal("cross-user project collision")
	}
	p := DefaultProjectPolicy()
	safe := `services:
  web:
    image: busybox:1.36
    command: [httpd, -f, -p, "8080", -h, /app]
    cpus: 0.1
    mem_limit: 64m
    ports: ["0.0.0.0:43128:8080"]
    volumes: ["./data:/app:ro"]
`
	canonical, err := CanonicalizeProject([]byte(safe), a, "/managed/"+a, p)
	if err != nil || !strings.Contains(string(canonical), "/managed/"+a+"/data") {
		t.Fatalf("normal project: %s %v", canonical, err)
	}
	for _, bad := range []string{strings.Replace(safe, "busybox:1.36", "unapproved:1", 1), strings.Replace(safe, "./data", "/etc", 1), strings.Replace(safe, "43128", "22", 1), strings.Replace(safe, "0.0.0.0:43128:8080", "43128:8080", 1), strings.Replace(safe, "    cpus: 0.1", "    cpus: 2", 1), strings.Replace(safe, "    cpus: 0.1", "    privileged: true\n    cpus: 0.1", 1), strings.Replace(safe, "    cpus: 0.1", "    network_mode: host\n    cpus: 0.1", 1), strings.Replace(safe, "/app:ro", "/proc:ro", 1)} {
		if _, err := CanonicalizeProject([]byte(bad), a, "/managed/"+a, p); err == nil {
			t.Fatal("dangerous configuration accepted")
		}
	}
}

func TestManagedProjectKeepsPortableNoNewPrivileges(t *testing.T) {
	name, _ := ProjectRuntimeName("u1", "safe-project")
	canonical, err := CanonicalizeProject([]byte(`services:
  web: {image: "busybox:1.36", cpus: 0.1, mem_limit: 64m}
`), name, "/managed/"+name, DefaultProjectPolicy())
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(canonical, &result); err != nil {
		t.Fatal(err)
	}
	service := result["services"].(map[string]any)["web"].(map[string]any)
	options := service["security_opt"].([]any)
	if len(options) != 1 || options[0] != "no-new-privileges" {
		t.Fatalf("managed projects must retain the portable privilege restriction: %v", options)
	}
	if service["cap_drop"].([]any)[0] != "ALL" || service["read_only"] != true {
		t.Fatal("portable spelling must not weaken container confinement")
	}
}
func TestPolicyRejectsMalformedTrailingContentAndUnsafeLimits(t *testing.T) {
	for _, raw := range []string{`{"images":["busybox:1.36"],"portMin":10240,"portMax":60000,"cpuMilli":500,"memoryMiB":256} extra`, `{"images":["bad"],"portMin":1,"portMax":60000,"cpuMilli":500,"memoryMiB":256}`} {
		if _, err := DecodeProjectPolicy(raw); err == nil {
			t.Fatal("invalid policy accepted")
		}
	}
}

func TestProjectSumNotJustPerServiceLimits(t *testing.T) {
	p := DefaultProjectPolicy()
	name, _ := ProjectRuntimeName("u", "normal")
	data := []byte(`services:
  a: {image: "busybox:1.36", cpus: 0.3, mem_limit: 160m}
  b: {image: "busybox:1.36", cpus: 0.3, mem_limit: 160m}
`)
	if _, err := CanonicalizeProject(data, name, "/owned/"+name, p); err == nil {
		t.Fatal("cumulative overcommit accepted")
	}
}

func TestProjectNonRootIdentityAndNoComposeEnvironmentInterpolation(t *testing.T) {
	name, _ := ProjectRuntimeName("u", "normal")
	safe := `services:
  web: {image: "busybox:1.36", user: "1000:1000", cpus: 0.1, mem_limit: 64m, command: [httpd], volumes: ["./files:/app:ro", "./data:/data:rw"]}
`
	if _, err := CanonicalizeProject([]byte(safe), name, "/owned/"+name, DefaultProjectPolicy()); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"$PATH", "${PATH}", "$$PATH"} {
		bad := strings.Replace(safe, "[httpd]", `["`+value+`"]`, 1)
		if _, err := CanonicalizeProject([]byte(bad), name, "/owned/"+name, DefaultProjectPolicy()); err == nil {
			t.Fatal("broker environment interpolation accepted")
		}
	}
	for _, value := range []string{"root", "0:0", "1000", "1000:0"} {
		bad := strings.Replace(safe, "1000:1000", value, 1)
		if _, err := CanonicalizeProject([]byte(bad), name, "/owned/"+name, DefaultProjectPolicy()); err == nil {
			t.Fatal("invalid explicit identity accepted")
		}
	}
}

func TestProjectEnvironmentIsBoundedAndNeverReadsBrokerHostVariables(t *testing.T) {
	name, _ := ProjectRuntimeName("u", "application")
	base := `services:
  app: {image: "busybox:1.36", user: "1000:1000", cpus: 0.1, mem_limit: 64m, environment: {APP_MESSAGE: "${HOST_SECRET} $PATH $$literal"}}
`
	result, err := CanonicalizeProject([]byte(base), name, "/owned/"+name, DefaultProjectPolicy())
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if json.Unmarshal(result, &decoded) != nil {
		t.Fatal("canonical config was invalid")
	}
	value := decoded["services"].(map[string]any)["app"].(map[string]any)["environment"].(map[string]any)["APP_MESSAGE"]
	if value != "$${HOST_SECRET} $$PATH $$$$literal" {
		t.Fatalf("nonliteral value: %q", value)
	}
	for _, mutation := range []string{
		strings.Replace(base, `APP_MESSAGE: "${HOST_SECRET} $PATH $$literal"`, `APP_MESSAGE: null`, 1),
		strings.Replace(base, `APP_MESSAGE: "${HOST_SECRET} $PATH $$literal"`, `APP_MESSAGE: 42`, 1),
		strings.Replace(base, `APP_MESSAGE: "${HOST_SECRET} $PATH $$literal"`, `"INVALID=NAME": "value"`, 1),
		strings.Replace(base, `APP_MESSAGE: "${HOST_SECRET} $PATH $$literal"`, `APP_MESSAGE: "`+strings.Repeat("x", 4097)+`"`, 1),
		strings.Replace(base, `environment: {APP_MESSAGE: "${HOST_SECRET} $PATH $$literal"}`, `env_file: "/etc/environment"`, 1),
	} {
		if _, err := CanonicalizeProject([]byte(mutation), name, "/owned/"+name, DefaultProjectPolicy()); err == nil {
			t.Fatal("unsafe environment accepted")
		}
	}
}

func TestProjectEnvironmentCountAndTotalBoundaries(t *testing.T) {
	name, _ := ProjectRuntimeName("u", "limits")
	for _, test := range []struct {
		count, valueBytes int
		allowed           bool
	}{{64, 1, true}, {65, 1, false}, {4, 4090, true}, {5, 4096, false}} {
		values := map[string]string{}
		for i := 0; i < test.count; i++ {
			values[fmt.Sprintf("K%02d", i)] = strings.Repeat("v", test.valueBytes)
		}
		source, _ := json.Marshal(map[string]any{"services": map[string]any{"app": map[string]any{"image": "busybox:1.36", "cpus": 0.1, "mem_limit": "64m", "environment": values}}})
		_, err := CanonicalizeProject(source, name, "/owned/"+name, DefaultProjectPolicy())
		if (err == nil) != test.allowed {
			t.Fatalf("count=%d size=%d accepted=%v", test.count, test.valueBytes, err == nil)
		}
	}
}

func TestProjectOfficialInitializationMountHasSafeDottedDirectory(t *testing.T) {
	name, _ := ProjectRuntimeName("user", "database-project")
	source := `services:
  db: {image: "busybox:1.36", user: "70:70", cpus: 0.25, mem_limit: 128m, volumes: ["./files:/docker-entrypoint-initdb.d:ro", "./data:/data:rw"]}
`
	if _, err := CanonicalizeProject([]byte(source), name, "/managed/"+name, DefaultProjectPolicy()); err != nil {
		t.Fatal("safe image initialization directory rejected", err)
	}
	for _, target := range []string{"/etc/../proc", "/proc/a.conf", "/sys/a.conf", "/dev/a.conf", "/app/./config"} {
		bad := strings.Replace(source, "/docker-entrypoint-initdb.d", target, 1)
		if _, err := CanonicalizeProject([]byte(bad), name, "/managed/"+name, DefaultProjectPolicy()); err == nil {
			t.Fatal("unsafe or noncanonical mount accepted", target)
		}
	}
}

func TestProjectRefusalNamesTheRuleThatWasBroken(t *testing.T) {
	name, _ := ProjectRuntimeName("u1", "safe-project")
	for yaml, want := range map[string]string{
		`{image: "nginx:latest", cpus: 0.1, mem_limit: 64m}`:                      "approved list",
		`{image: "busybox:1.36", mem_limit: 64m}`:                                 "cpus and mem_limit",
		`{image: "busybox:1.36", cpus: 0.1, mem_limit: 64m, ports: ["18093:80"]}`: "name the address",
		`{image: "busybox:1.36", cpus: 0.1, mem_limit: 64m, privileged: true}`:    "does not allow",
	} {
		_, err := CanonicalizeProject([]byte("services:\n  web: "+yaml+"\n"), name, "/managed/"+name, DefaultProjectPolicy())
		if err == nil || !strings.Contains(projectDenialMessage(err), want) {
			t.Errorf("%s: %v", yaml, err)
		}
	}
}
