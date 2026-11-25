//go:build linux

package dockerbroker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

type fakeRunner struct {
	calls   [][]string
	output  map[string]string
	err     map[string]error
	results []fakeResult
}

type fakeResult struct {
	output string
	err    error
}

func (f *fakeRunner) Run(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string(nil), args...))
	if len(f.results) > 0 {
		result := f.results[0]
		f.results = f.results[1:]
		return result.output, result.err
	}
	key := strings.Join(args, " ")
	return f.output[key], f.err[key]
}

func TestCreatePullsOnlyAllowlistedImageAndVerifiesAvailability(t *testing.T) {
	request := protocol.DockerRequest{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "test", ImageRef: "alpine:3.20", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 64}
	runner := &fakeRunner{results: []fakeResult{
		{},
		{output: "pulled"},
		{output: "sha256:0123456789abcdef"},
		{output: "container-id"},
	}}
	response := (&handler{uid: 1001, runner: runner}).execute(context.Background(), request)
	if !response.Success || len(runner.calls) != 4 {
		t.Fatalf("create response=%+v calls=%v", response, runner.calls)
	}
	want := [][]string{{"images", "-q", "alpine:3.20"}, {"pull", "alpine:3.20"}, {"images", "-q", "alpine:3.20"}}
	for i := range want {
		if !reflect.DeepEqual(runner.calls[i], want[i]) {
			t.Fatalf("call[%d]=%v want %v", i, runner.calls[i], want[i])
		}
	}
	if runner.calls[3][0] != "create" {
		t.Fatalf("final call should create after image verification: %v", runner.calls[3])
	}
}

func TestCreateDoesNotRunWhenApprovedImagePullFails(t *testing.T) {
	request := protocol.DockerRequest{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "test", ImageRef: "alpine:3.20", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 64}
	runner := &fakeRunner{results: []fakeResult{{}, {err: errors.New("network unavailable")}}}
	response := (&handler{uid: 1001, runner: runner}).execute(context.Background(), request)
	if response.Success || len(runner.calls) != 2 || runner.calls[1][0] != "pull" {
		t.Fatalf("failed pull must not create container: response=%+v calls=%v", response, runner.calls)
	}
}

func TestHandlerRequiresExpectedPeerAndStructuredRequest(t *testing.T) {
	runner := &fakeRunner{output: map[string]string{}}
	h := &handler{uid: 1001, runner: runner}
	requestBody, _ := json.Marshal(protocol.DockerRequest{Action: "status"})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/action", strings.NewReader(string(requestBody)))
	h.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("missing peer uid status=%d", recorder.Code)
	}
	ctxReq := httptest.NewRequest(http.MethodPost, "/v1/action", strings.NewReader(string(requestBody)))
	ctxReq = ctxReq.WithContext(context.WithValue(ctxReq.Context(), peerUIDKey{}, uint32(1001)))
	ctxRecorder := httptest.NewRecorder()
	h.ServeHTTP(ctxRecorder, ctxReq)
	wantStatusCalls := [][]string{
		{"--version"},
		{"version", "--format", "{{.Server.Version}}"},
		{"compose", "version", "--short"},
	}
	if ctxRecorder.Code != http.StatusOK || !reflect.DeepEqual(runner.calls, wantStatusCalls) {
		t.Fatalf("authorized request status=%d calls=%v body=%s", ctxRecorder.Code, runner.calls, ctxRecorder.Body.String())
	}
}

// The broker may change any container on the host except the panel's own
// infrastructure containers (unmanaged containers named server-panel*).
func TestPanelInfrastructureContainersCannotBeMutated(t *testing.T) {
	id := "0123456789abcdef01234567"
	fullID := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	inspectKey := "inspect --format {{.Id}}|{{.Name}}|{{json .Config.Labels}} " + id
	managedLabels := `{"com.server-panel.managed":"true","com.server-panel.owner":"server-panel"}`
	runner := &fakeRunner{output: map[string]string{inspectKey: fullID + "|/my-site|" + managedLabels}}
	h := &handler{uid: 1001, runner: runner}
	response := h.execute(context.Background(), protocol.DockerRequest{Action: "restart", ContainerID: id, Confirm: true})
	if !response.Success || len(runner.calls) != 2 || !reflect.DeepEqual(runner.calls[1], []string{"restart", fullID}) {
		t.Fatalf("managed restart=%+v calls=%v", response, runner.calls)
	}
	runner = &fakeRunner{output: map[string]string{inspectKey: fullID + "|/nginx|{}"}}
	h.runner = runner
	response = h.execute(context.Background(), protocol.DockerRequest{Action: "restart", ContainerID: id, Confirm: true})
	if !response.Success || len(runner.calls) != 2 || !reflect.DeepEqual(runner.calls[1], []string{"restart", fullID}) {
		t.Fatalf("restart of an ordinary host container=%+v calls=%v", response, runner.calls)
	}
	for _, name := range []string{"/server-panel", "/server-panel-postgres"} {
		runner = &fakeRunner{output: map[string]string{inspectKey: fullID + "|" + name + `|{"com.server-panel.owner":"someone-else"}`}}
		h.runner = runner
		response = h.execute(context.Background(), protocol.DockerRequest{Action: "remove", ContainerID: id, Confirm: true})
		if response.Success || len(runner.calls) != 1 {
			t.Fatalf("panel infrastructure container %s mutation was not denied: %+v calls=%v", name, response, runner.calls)
		}
	}
}

func TestManagedContainerMutationRequiresCanonicalID(t *testing.T) {
	runner := &fakeRunner{output: map[string]string{"inspect --format {{.Id}}|{{json .Config.Labels}} acceptance-name": "not-an-id|{\"com.server-panel.managed\":\"true\",\"com.server-panel.owner\":\"server-panel\"}"}}
	response := (&handler{uid: 1001, runner: runner}).execute(context.Background(), protocol.DockerRequest{Action: "stop", ContainerID: "acceptance-name", Confirm: true})
	if response.Success || len(runner.calls) != 1 {
		t.Fatalf("invalid inspected ID must fail before mutation: response=%+v calls=%v", response, runner.calls)
	}
}

func TestBrokerCreateHasNoHostAccessArguments(t *testing.T) {
	request := protocol.DockerRequest{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "test", ImageRef: "alpine:3.20", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 250, MemoryMiB: 128}
	if err := ValidateRequest(request); err != nil {
		t.Fatal(err)
	}
	args := brokerArgs(request)
	joined := strings.Join(args, " ")
	for _, forbidden := range []string{"--privileged", "--device", "--volume", "--mount", "--cap-add", "--network host", "-p "} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("dangerous option %q in %q", forbidden, joined)
		}
	}
	for _, required := range []string{"--cpus 0.250", "--memory 128m", "--network none", "--security-opt no-new-privileges", "--cap-drop ALL", ManagedLabel + "=" + ManagedValue, OwnerLabel + "=" + OwnerValue} {
		if !strings.Contains(joined, required) {
			t.Fatalf("missing constraint %q in %q", required, joined)
		}
	}
	if strings.Contains(joined, "no-new-privileges:") || strings.Contains(joined, "no-new-privileges=") {
		t.Fatalf("Docker 1.13-incompatible security option syntax in %q", joined)
	}
}

func TestBrokerMapsProductActionsToDockerCLICommands(t *testing.T) {
	for action, want := range map[string][]string{
		"start":   {"start", "0123456789abcdef"},
		"stop":    {"stop", "0123456789abcdef"},
		"restart": {"restart", "0123456789abcdef"},
		"remove":  {"rm", "0123456789abcdef"},
	} {
		request := protocol.DockerRequest{Action: action, ContainerID: "0123456789abcdef", Confirm: true}
		if got := brokerArgs(request); !reflect.DeepEqual(got, want) {
			t.Errorf("brokerArgs(%q) = %#v, want %#v", action, got, want)
		}
	}
}

func TestSafeDockerOperationFailureIsUsefulAndSecretFree(t *testing.T) {
	if got := safeDockerOperationFailure("start", "OCI runtime create failed: permission denied at /private/path token=secret", errors.New("exit status 125")); got != "Docker host denied the operation" {
		t.Fatalf("safe failure message = %q", got)
	}
	if got := safeDockerOperationFailure("create", "Error: no space left on device password=secret", errors.New("exit status 1")); got != "Docker host storage is full" {
		t.Fatalf("safe storage message = %q", got)
	}
	if got := safeDockerOperationFailure("create", "failed to create endpoint x on network bridge: adding interface veth1 to bridge docker0 failed: Device does not exist", errors.New("exit status 1")); !strings.Contains(got, "bridge may be missing") {
		t.Fatalf("safe bridge message = %q", got)
	}
	if got := safeDockerOperationFailure("start", "", context.DeadlineExceeded); got != "Docker operation timed out" {
		t.Fatalf("safe timeout message = %q", got)
	}
	if got := safeDockerOperationFailure("start", `oci runtime error: starting container process caused "exec: \"httpd\": executable file not found in $PATH"`, errors.New("exit status 1")); got != "Container start command was not found in the image; check the start command" {
		t.Fatalf("safe missing-command message = %q", got)
	}
}

func TestRegistryFailureDoesNotDiscloseUpstreamDetails(t *testing.T) {
	for _, output := range []string{"failed to resolve reference: registry.example: connect: connection refused token=secret", "failed to resolve reference: i/o timeout password=secret"} {
		got := safeDockerOperationFailure("project_up", output, errors.New("exit status 1"))
		if got != "Container image registry is unreachable; check DNS and outbound HTTPS or select an approved reachable image" {
			t.Fatalf("unexpected error %q", got)
		}
	}
	if got := safeDockerOperationFailure("project_up", "toomanyrequests: token=secret", errors.New("exit status 1")); got != "Container image registry rate limit exceeded; retry manually later or select an approved image" {
		t.Fatalf("unexpected rate-limit error %q", got)
	}
}

func TestRemoveStaleSocketRecoversAfterUncleanExit(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("stale socket ownership recovery requires root")
	}
	socket := filepath.Join(t.TempDir(), "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	unixListener, ok := listener.(*net.UnixListener)
	if !ok {
		t.Fatal("listener is not Unix")
	}
	unixListener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(socket); err != nil {
		t.Fatalf("stale socket fixture was not retained: %v", err)
	}
	if err := removeStaleSocket(socket); err != nil {
		t.Fatalf("removeStaleSocket rejected an unreachable stale socket: %v", err)
	}
	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale socket still exists, lstat error=%v", err)
	}
}

func TestRemoveStaleSocketNeverUnlinksActiveListener(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("broker sockets are root-owned in production")
	}
	socket := filepath.Join(t.TempDir(), "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	unixListener := listener.(*net.UnixListener)
	unixListener.SetUnlinkOnClose(false)
	if err := removeStaleSocket(socket); err == nil {
		t.Fatal("active broker listener was treated as stale")
	}
	if _, err := os.Lstat(socket); err != nil {
		t.Fatalf("active socket path was removed: %v", err)
	}
}

func TestClientFailsClosedWhenBrokerSocketIsStale(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "broker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	listener.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	response, handled := Request(context.Background(), socket, protocol.DockerRequest{Action: "remove", ContainerID: "0123456789abcdef01234567", Confirm: true})
	if !handled || response.Error == "" {
		t.Fatalf("stale broker socket must be handled as a terminal failure: response=%+v handled=%v", response, handled)
	}
}

func TestProjectPrivilegeNotInheritedFromAgentSocketAccess(t *testing.T) {
	h := &handler{uid: 1001, runner: &fakeRunner{}}
	body, _ := json.Marshal(protocol.DockerRequest{Action: "project_policy_set", Confirm: true, BrokerPolicy: `{"images":["busybox:1.36"],"portMin":10240,"portMax":60000,"cpuMilli":500,"memoryMiB":256}`})
	r := httptest.NewRequest(http.MethodPost, "/v1/action", strings.NewReader(string(body)))
	r = r.WithContext(context.WithValue(r.Context(), peerUIDKey{}, uint32(1001)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unprivileged peer may change policy: %d", w.Code)
	}
}

func TestProjectChannelRequiresAgentMainProcessNotTerminalChild(t *testing.T) {
	for _, pid := range []int32{2001, 2002} {
		h := &handler{uid: 1001, runner: &fakeRunner{}, agentProcess: func(_ context.Context, got int32) bool { return got == 2001 }}
		r := httptest.NewRequest(http.MethodPost, "/v1/action", strings.NewReader(`{"action":"project_policy_get"}`))
		ctx := context.WithValue(r.Context(), peerUIDKey{}, uint32(1001))
		r = r.WithContext(context.WithValue(ctx, peerPIDKey{}, pid))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if pid == 2001 && w.Code != http.StatusOK {
			t.Fatalf("service process rejected: %d", w.Code)
		}
		if pid != 2001 && w.Code != http.StatusForbidden {
			t.Fatal("terminal child inherited project authorization")
		}
	}
}

func TestManagedCreateRejectsTerminalChildBeforePrivilegedExecution(t *testing.T) {
	runner := &fakeRunner{}
	h := &handler{uid: 1001, runner: runner, agentProcess: func(_ context.Context, pid int32) bool { return pid == 2001 }}
	body, _ := json.Marshal(protocol.DockerRequest{Action: "create", Confirm: true, ProjectOwner: "member", ContainerName: "my-site", ImageRef: "busybox:1.36", CommandProfile: dockerpolicy.ManagedCommandProfile, CPUMilli: 100, MemoryMiB: 64})
	r := httptest.NewRequest(http.MethodPost, "/v1/action", strings.NewReader(string(body)))
	ctx := context.WithValue(r.Context(), peerUIDKey{}, uint32(1001))
	r = r.WithContext(context.WithValue(ctx, peerPIDKey{}, int32(2002)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || len(runner.calls) != 0 {
		t.Fatal("terminal child can invoke managed container creation")
	}
}

func TestComposeBrokerExplainsDirectHostPathRejection(t *testing.T) {
	post := func(h *handler, composeFile string, pid int32) (int, protocol.DockerResponse) {
		t.Helper()
		body, err := json.Marshal(protocol.DockerRequest{Action: "compose_up", ComposeFile: composeFile, Confirm: true})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/action", strings.NewReader(string(body)))
		ctx := context.WithValue(req.Context(), peerUIDKey{}, uint32(1001))
		if pid != 0 {
			ctx = context.WithValue(ctx, peerPIDKey{}, pid)
		}
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, req.WithContext(ctx))
		var response protocol.DockerResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatalf("response status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		return recorder.Code, response
	}
	runner := &fakeRunner{}
	// A caller that is not the authenticated Agent cannot run path-based Compose at all.
	h := &handler{uid: 1001, runner: runner}
	code, response := post(h, "/home/ubuntu/.local/share/server-panel/compose/apps/compose.yml", 0)
	if code != http.StatusForbidden || response.Error != "Project operations require the authenticated privileged product channel" {
		t.Fatalf("unauthenticated path-based compose: status=%d response=%+v", code, response)
	}
	// The Agent gets a clear reason when the file is in a protected system directory.
	h = &handler{uid: 1001, runner: runner, agentProcess: func(_ context.Context, pid int32) bool { return pid == 2001 }}
	code, response = post(h, "/etc/app/compose.yml", 2001)
	if code != http.StatusForbidden || response.Error != "Path-based Compose is restricted to acceptance fixtures; use a managed Compose project request" {
		t.Fatalf("protected path-based compose: status=%d response=%+v", code, response)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("rejected compose requests ran docker: %v", runner.calls)
	}
}
