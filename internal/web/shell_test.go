package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	_ "modernc.org/sqlite"
)

type fakeMonitoringCollector struct {
	sample monitoring.Sample
	user   hosts.User
	hostID string
}

func (f *fakeMonitoringCollector) History(context.Context, string, string) ([]monitoring.HistoryPoint, error) {
	return []monitoring.HistoryPoint{{CPU: monitoring.Metric{Average: 12}}}, nil
}

func (f *fakeMonitoringCollector) Collect(_ context.Context, user hosts.User, hostID string) (monitoring.Sample, error) {
	f.user, f.hostID = user, hostID
	return f.sample, nil
}

func TestLoginSetsStrictHttpOnlySessionCookie(t *testing.T) {
	server := NewServer(NewTestServices())

	form := url.Values{"username": {"admin"}, "password": {"correct-password"}}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)

	if response.Code != http.StatusFound || response.Header().Get("Location") != "/servers" {
		t.Fatalf("login response = %d %q", response.Code, response.Header().Get("Location"))
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("login cookies = %#v", cookies)
	}
	cookie := cookies[0]
	if cookie.Name != sessionCookie || !cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Value == "" {
		t.Fatalf("session cookie does not meet security contract: %#v", cookie)
	}
}

func TestHealthIsUnauthenticatedAndIdentifiesV7(t *testing.T) {
	response := httptest.NewRecorder()
	NewServer(NewTestServices()).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"version":"v8.9.0"`) {
		t.Fatalf("health response = %d %s", response.Code, response.Body.String())
	}
}

func TestReadyReportsRuntimeDependencies(t *testing.T) {
	response := httptest.NewRecorder()
	NewServer(NewTestServices()).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"status":"not_ready"`) || !strings.Contains(response.Body.String(), `"remote_desktop":false`) || !strings.Contains(response.Body.String(), `"degraded":true`) {
		t.Fatalf("ready response = %d %s", response.Code, response.Body.String())
	}
}

func TestReadyKeepsCoreServiceableWhenOptionalDependenciesAreMissing(t *testing.T) {
	services := NewTestServices()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	services.Database = database
	server := NewServer(services)
	server.frontendManifestOK = true
	server.runtimeMeta.FrontendHash = "test-frontend"
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"status":"degraded"`) || !strings.Contains(response.Body.String(), `"optionalChecks"`) {
		t.Fatalf("degraded ready response = %d %s", response.Code, response.Body.String())
	}
}

func TestWindowsInstallCommandAllowsExternalHTTPArtifact(t *testing.T) {
	server := NewServer(NewTestServices())
	request := httptest.NewRequest(http.MethodGet, "http://panel.example.test/servers", nil)
	checksum := strings.Repeat("a", 64)

	for _, test := range []struct {
		name     string
		artifact string
		checksum string
		want     bool
	}{
		{name: "http artifact", artifact: "http://panel.example.test/downloads/agent.exe", checksum: checksum, want: true},
		{name: "quoted artifact", artifact: "http://panel.example.test/downloads/agent'quoted.exe", checksum: checksum, want: true},
		{name: "https artifact", artifact: "https://downloads.example.test/agent.exe", checksum: checksum, want: true},
		{name: "invalid checksum", artifact: "http://panel.example.test/downloads/agent.exe", checksum: "not-a-checksum"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("PANEL_V4_WINDOWS_AGENT_URI", test.artifact)
			t.Setenv("PANEL_V4_WINDOWS_AGENT_SHA256", test.checksum)
			command := server.windowsInstallCommand(request, "registration-token")
			if (command != "") != test.want {
				t.Fatalf("install command=%q", command)
			}
			if test.name == "quoted artifact" && !strings.Contains(command, "agent''quoted.exe") {
				t.Fatalf("PowerShell artifact argument was not escaped: %q", command)
			}
		})
	}
}

func TestWindowsInstallCommandUsesTrustedExternalHTTPS(t *testing.T) {
	services := NewTestServices()
	policy, err := ParseTrustedProxyPolicy("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	services.ProxyPolicy = policy
	server := NewServer(services)
	request := httptest.NewRequest(http.MethodGet, "http://panel.example.test/servers", nil)
	request.RemoteAddr = "10.8.0.2:1234"
	request.Header.Set("X-Forwarded-Proto", "https")
	t.Setenv("PANEL_V4_WINDOWS_AGENT_URI", "http://panel.example.test/downloads/agent.exe")
	t.Setenv("PANEL_V4_WINDOWS_AGENT_SHA256", strings.Repeat("a", 64))
	command := server.windowsInstallCommand(request, "registration-token")
	if !strings.Contains(command, "https://panel.example.test") {
		t.Fatalf("trusted HTTPS install command did not use external HTTPS URL: %q", command)
	}
}

func TestWindowsInstallerMigrationRecoverySourceContract(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "deploy", "agent", "install-windows.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, expected := range []string{
		"-Wait -PassThru",
		"exit $elevated.ExitCode",
		"$restartExistingService",
		"$serviceCommand = '\"' + $binary + '\" run --config \"' + $config + '\"'",
		"function Set-AgentServiceConfiguration",
		"Set-ItemProperty -LiteralPath $serviceKey -Name ImagePath -Value $PathName",
		"Set-ItemProperty -LiteralPath $serviceKey -Name Start -Type DWord -Value 2",
		"Set-ItemProperty -LiteralPath $serviceKey -Name ObjectName -Value 'LocalSystem'",
		"$updated.StartName -ne 'LocalSystem'",
		"function Invoke-AgentUpdatePanelURL",
		"-RedirectStandardError $stderr",
		"$editionID = (Get-ItemProperty 'HKLM:\\SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion' -ErrorAction SilentlyContinue).EditionID",
		"$editionID -match '(?i)^core'",
		"$key = [byte[]](0xE8,0x4A,0xD6,0x60,0xC4,0x72,0x1A,0xE0)",
		"TransformFinalBlock($plain,0,8)",
		"& icacls $config /inheritance:r /grant:r 'SYSTEM:F' 'Administrators:F'",
		"config-pre-migration-",
		"Copy-Item -LiteralPath $previousBinary -Destination $binary -Force",
		"try {",
		"} finally {",
		"Start-Service -Name ServerPanelV4Agent -ErrorAction Stop",
	} {
		if !strings.Contains(source, expected) {
			t.Fatalf("Windows installer must retain migration recovery contract %q", expected)
		}
	}
}

func TestWindowsInstallCommandMaterializesBootstrapForSelfElevation(t *testing.T) {
	server := NewServer(NewTestServices())
	request := httptest.NewRequest(http.MethodGet, "http://panel.example.test/servers", nil)
	t.Setenv("PANEL_V4_WINDOWS_AGENT_URI", "http://panel.example.test/downloads/agent.exe")
	t.Setenv("PANEL_V4_WINDOWS_AGENT_SHA256", strings.Repeat("a", 64))
	command := server.windowsInstallCommand(request, "registration-token")
	if !strings.Contains(command, "-OutFile $p") || !strings.Contains(command, "& $p -PanelUrl") || strings.Contains(command, "[scriptblock]::Create") {
		t.Fatalf("Windows install command must materialize bootstrap before self-elevation: %q", command)
	}
}

func TestLoginRejectsOversizedFormBody(t *testing.T) {
	server := NewServer(NewTestServices())
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password="+strings.Repeat("x", 9<<10)))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("oversized login response = %d", response.Code)
	}
}

func TestValidateStaticDirRequiresDirectory(t *testing.T) {
	directory := t.TempDir()
	if err := ValidateStaticDir(directory); err != nil {
		t.Fatalf("directory should be valid: %v", err)
	}
	if err := ValidateStaticDir(filepath.Join(directory, "missing")); err == nil {
		t.Fatal("missing static directory must fail validation")
	}
}

func TestValidateLegacyRootRequiresShellStylesheets(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "css"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "css", "styles.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLegacyRoot(root); err == nil {
		t.Fatal("missing v3.css must fail legacy root validation")
	}
	if err := os.WriteFile(filepath.Join(root, "css", "v3.css"), []byte(":root{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLegacyRoot(root); err != nil {
		t.Fatalf("complete legacy root should validate: %v", err)
	}
}

func TestShellRedirectsUnauthenticatedUsersAndRendersSelectedHost(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	request := httptest.NewRequest(http.MethodGet, "/servers", nil)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/login" {
		t.Fatalf("unauthenticated response = %d %q", response.Code, response.Header().Get("Location"))
	}

	session, _, err := services.Auth.Login(request.Context(), "admin", "correct-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: session.Token}
	request = httptest.NewRequest(http.MethodGet, "/servers?host=host-1", nil)
	request.AddCookie(cookie)
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "演示主机") {
		t.Fatalf("shell response = %d %s", response.Code, response.Body.String())
	}
}

func TestLegacyLayoutIsTheSingleShellForV4AndPendingPages(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/servers", "/monitor?host=host-1", "/software", "/alerts", "/hosts/host-1/monitoring"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		body := response.Body.String()
		if response.Code != http.StatusOK || !strings.Contains(body, `id="panelNavigation"`) || !strings.Contains(body, `/legacy/css/v3.css`) || !strings.Contains(body, "服务器管理面板") || !strings.Contains(body, `id="themeToggle"`) || !strings.Contains(body, `id="aiLauncher"`) || !strings.Contains(body, `meta name="panel-app-version" content="v8.9.0"`) {
			t.Fatalf("unified shell %s = %d %s", path, response.Code, body)
		}
		if strings.Contains(body, `<header class="top">`) || !strings.Contains(body, `class="topbar"`) || strings.Count(body, `data-panel-route=`) != 10 {
			t.Fatalf("page %s rendered a second V4 shell", path)
		}
	}
	if !strings.Contains(func() string {
		request := httptest.NewRequest(http.MethodGet, "/software", nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return response.Body.String()
	}(), "软件部署") {
		t.Fatal("software page must render the Go deployment workspace")
	}
}

func TestLegacyVisualAssetsAreServedOutsideTheV4StaticTree(t *testing.T) {
	services := NewTestServices()
	services.LegacyRoot = filepath.Join("..", "..")
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/legacy/css/v3.css", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "--card-radius") {
		t.Fatalf("legacy CSS response = %d", response.Code)
	}
	response = httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/legacy/build/panel.exe", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("legacy asset mount must reject build artifacts, got %d", response.Code)
	}
	for _, path := range []string{"/legacy/js/app.js", "/legacy/images/logo.svg", "/legacy/icons/server.svg"} {
		response = httptest.NewRecorder()
		NewServer(services).ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("legacy asset mount must reject %s, got %d", path, response.Code)
		}
	}
}

func TestMonitoringCurrentRequiresSessionAndReturnsServerSample(t *testing.T) {
	services := NewTestServices()
	collector := &fakeMonitoringCollector{sample: monitoring.Sample{Hostname: "vm-01", ProcessCount: 7}}
	services.Monitor = collector
	server := NewServer(services)
	unauthenticated := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/host-1/monitor/current", nil)
	unauthenticatedResponse := httptest.NewRecorder()
	server.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated monitor response = %d", unauthenticatedResponse.Code)
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/host-1/monitor/current", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "vm-01") || collector.user.ID != "admin-1" || collector.hostID != "host-1" {
		t.Fatalf("monitor response = %d %s, collector = %#v", response.Code, response.Body.String(), collector)
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body["success"] != true {
		t.Fatalf("monitor JSON = %#v, %v", body, err)
	}
}

func TestMonitoringHistoryRequiresAuthorizedHost(t *testing.T) {
	services := NewTestServices()
	services.Monitor = &fakeMonitoringCollector{}
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/host-1/monitor/history?range=6h", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"range":"6h"`) {
		t.Fatalf("history response = %d %s", response.Code, response.Body.String())
	}
	denied := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/no-access/monitor/history", nil)
	denied.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	deniedResponse := httptest.NewRecorder()
	server.ServeHTTP(deniedResponse, denied)
	if deniedResponse.Code != http.StatusForbidden {
		t.Fatalf("denied history = %d", deniedResponse.Code)
	}
}

func TestMonitoringAPIAppliesMemberHostAccess(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "allowed", Enabled: true}, hosts.Host{ID: "denied", Enabled: true}), map[string][]string{"member": {"allowed"}}), StaticDir: filepath.Join("web", "static"), Monitor: &fakeMonitoringCollector{sample: monitoring.Sample{Hostname: "allowed"}}}
	session, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	for hostID, want := range map[string]int{"allowed": http.StatusOK, "denied": http.StatusForbidden} {
		request := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/"+hostID+"/monitor/current", nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("member host %s = %d, want %d", hostID, response.Code, want)
		}
	}
}

func TestHostAPIRestrictsMutationsToAdminsAndNeverReturnsSecrets(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "windows", Name: "Windows", Address: "192.0.2.20", ConnectionMode: "agent", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, map[string][]string{"member": {"windows"}}), HostManager: hosts.NewService(repository), StaticDir: filepath.Join("web", "static")}
	server := NewServer(services)
	adminSession, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"ID":"linux-direct","Name":"Linux","Address":"192.0.2.10","ConnectionMode":"direct","CredentialID":"credential-ref","SSHPort":22,"RDPPort":3389,"OS":"linux","Environment":"vmware","MonitorType":"auto","Password":"must-not-be-accepted"}`
	request := httptest.NewRequest(http.MethodPost, "/api/v4/hosts", strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), "must-not-be-accepted") || strings.Contains(response.Body.String(), "Password") {
		t.Fatalf("create host response=%d %s", response.Code, response.Body.String())
	}
	get := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/linux-direct", nil)
	get.AddCookie(&http.Cookie{Name: sessionCookie, Value: adminSession.Token})
	getResponse := httptest.NewRecorder()
	server.ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK || !strings.Contains(getResponse.Body.String(), "credential-ref") || strings.Contains(getResponse.Body.String(), "Password") {
		t.Fatalf("get host response=%d %s", getResponse.Code, getResponse.Body.String())
	}
	memberSession, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	memberCreate := httptest.NewRequest(http.MethodPost, "/api/v4/hosts", strings.NewReader(payload))
	memberCreate.Header.Set("Content-Type", "application/json")
	memberCreate.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	memberResponse := httptest.NewRecorder()
	server.ServeHTTP(memberResponse, memberCreate)
	if memberResponse.Code != http.StatusForbidden {
		t.Fatalf("member create response=%d", memberResponse.Code)
	}
	memberGet := httptest.NewRequest(http.MethodGet, "/api/v4/hosts/linux-direct", nil)
	memberGet.AddCookie(&http.Cookie{Name: sessionCookie, Value: memberSession.Token})
	memberGetResponse := httptest.NewRecorder()
	server.ServeHTTP(memberGetResponse, memberGet)
	if memberGetResponse.Code != http.StatusForbidden {
		t.Fatalf("member host response=%d", memberGetResponse.Code)
	}
}

func TestDashboardAPIAndProductionPageUseGoAggregate(t *testing.T) {
	services := NewTestServices()
	services.Dashboard = &dashboard.Service{Hosts: services.Hosts, Monitor: &fakeMonitoringCollector{sample: monitoring.Sample{CPU: monitoring.CPUSample{Usage: 12}, Memory: monitoring.MemorySample{Usage: 30}}}, Now: func() time.Time { return time.Date(2026, 8, 17, 12, 0, 0, 0, time.UTC) }}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v4/dashboard", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"dashboard"`) || !strings.Contains(response.Body.String(), `"cpuUsage":12`) {
		t.Fatalf("dashboard API = %d %s", response.Code, response.Body.String())
	}
	page := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	page.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	pageResponse := httptest.NewRecorder()
	NewServer(services).ServeHTTP(pageResponse, page)
	if pageResponse.Code != http.StatusOK || !strings.Contains(pageResponse.Body.String(), "仪表盘") || strings.Contains(pageResponse.Body.String(), "Backend pending") {
		t.Fatalf("dashboard page = %d %s", pageResponse.Code, pageResponse.Body.String())
	}
}

func TestFormalPagesNeverRenderLegacyPendingContent(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(services)
	for _, path := range []string{"/dashboard", "/servers", "/monitor", "/terminal", "/files", "/transfers", "/remote-desktop", "/software", "/docker", "/host-operations", "/services", "/processes", "/ports", "/cron", "/network", "/security", "/database", "/apps", "/websites", "/plugins", "/host-groups", "/automation", "/alerts", "/audit", "/settings"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
			response := httptest.NewRecorder()
			server.ServeHTTP(response, request)
			if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "Backend pending") {
				t.Fatalf("%s response=%d body=%s", path, response.Code, response.Body.String())
			}
		})
	}
}

func TestOperationPageExposesV5ManagementCenters(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/host-operations", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("operations page response=%d", response.Code)
	}
	for _, marker := range []string{"data-v5-management-centers", "href=\"/cron\"", "href=\"/apps\"", "href=\"/websites\""} {
		if !strings.Contains(response.Body.String(), marker) {
			t.Fatalf("operations page missing %q", marker)
		}
	}
}

func TestOperationAPIRejectsMemberCronMutation(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "allowed", Name: "Allowed", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true})
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: access, Operations: &hostoperations.Service{Hosts: access}}
	session, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/hosts/allowed/cron", strings.NewReader(`{"action":"create","name":"nightly","schedule":"0 2 * * *","command":"echo ok","confirm":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("member cron mutation response = %d %s", response.Code, response.Body.String())
	}
}

func TestOperationAPIRejectsUnauthorizedHostBeforeExecution(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "allowed", Name: "Allowed", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true}, hosts.Host{ID: "denied", Name: "Denied", Address: "192.0.2.11", ConnectionMode: "agent", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}}), Operations: &hostoperations.Service{Hosts: hosts.NewAccessResolver(repository, map[string][]string{"member": {"allowed"}})}}
	session, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/hosts/denied/operations", strings.NewReader(`{"area":"processes","action":"list"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unauthorized operation response = %d %s", response.Code, response.Body.String())
	}
}

func TestOperationAPIRejectsBodyAreaThatDoesNotMatchRoute(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin", Username: "admin", Role: "admin", Password: "password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "allowed", Name: "Allowed", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true})
	access := hosts.NewAccessResolver(repository, nil)
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: access, Operations: &hostoperations.Service{Hosts: access}}
	session, _, err := services.Auth.Login(context.Background(), "admin", "password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v4/hosts/allowed/services", strings.NewReader(`{"area":"overview","action":"get"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "area") {
		t.Fatalf("mismatched operation response = %d %s", response.Code, response.Body.String())
	}
}

func TestSelectedHostPrefersAuthorizedURLAndClearsStaleSession(t *testing.T) {
	services := NewTestServices()
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: session.Token}
	request := httptest.NewRequest(http.MethodGet, "/servers?host=host-1", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("URL selected host = %d", response.Code)
	}
	persisted, err := services.Auth.Session(context.Background(), session.Token)
	if err != nil || persisted.SelectedHostID != "host-1" {
		t.Fatalf("stored host = %#v, %v", persisted, err)
	}
	request = httptest.NewRequest(http.MethodGet, "/servers?host=forbidden", nil)
	request.AddCookie(cookie)
	response = httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("stale host page = %d %s", response.Code, response.Body.String())
	}
	persisted, err = services.Auth.Session(context.Background(), session.Token)
	if err != nil || persisted.SelectedHostID != "" {
		t.Fatalf("stale session = %#v, %v", persisted, err)
	}
}

func TestMonitorPageRendersTheSameServerSample(t *testing.T) {
	services := NewTestServices()
	services.Monitor = &fakeMonitoringCollector{sample: monitoring.Sample{Hostname: "vm-01", ProcessCount: 7, CPU: monitoring.CPUSample{Usage: 12.5}, Memory: monitoring.MemorySample{Usage: 50}}}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/monitor?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "12.5%") || !strings.Contains(response.Body.String(), ">7<") {
		t.Fatalf("monitor page response = %d %s", response.Code, response.Body.String())
	}
}

func TestTerminalPageLoadsThinXtermRuntimeForSelectedHost(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/terminal?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "/static/js/terminal-runtime-clean.js") || !strings.Contains(response.Body.String(), "data-host-id=\"host-1\"") {
		t.Fatalf("terminal page response = %d %s", response.Code, response.Body.String())
	}
}

func TestTerminalPageUsesBackendSelectedAgentShellTransport(t *testing.T) {
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "linux-agent", Name: "Linux Agent", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true}), nil)
	services.Agents = testAgentRepository(t, "linux-agent", "Linux")
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/terminal?host=linux-agent", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `data-terminal-url="/ws/v4/agent?hostId=linux-agent&amp;purpose=shell"`) || !strings.Contains(response.Body.String(), `data-terminal-transport="agent"`) {
		t.Fatalf("agent terminal page = %d %s", response.Code, response.Body.String())
	}
}

func TestFilesPageLoadsAuthorizedAgentFileSession(t *testing.T) {
	services := NewTestServices()
	services.Hosts = hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "agent-host", Name: "Agent", Address: "192.0.2.11", ConnectionMode: "agent", Enabled: true}), nil)
	services.Agents = testAgentRepository(t, "agent-host", "Linux")
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/files?host=agent-host", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `data-files-url="/ws/v4/agent?hostId=agent-host&amp;purpose=file"`) || !strings.Contains(response.Body.String(), `/static/js/files-runtime.js`) {
		t.Fatalf("agent files page = %d %s", response.Code, response.Body.String())
	}
}

type testDirectFiles struct{ http.Handler }

func (testDirectFiles) Available(hostID string) bool { return hostID == "host-1" }

func TestDirectFilesPageOnlyExposesConfiguredSFTPTransport(t *testing.T) {
	services := NewTestServices()
	services.DirectFiles = testDirectFiles{Handler: http.NotFoundHandler()}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/files?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `data-files-url="/ws/v4/files?hostId=host-1"`) {
		t.Fatalf("configured direct files page = %d %s", response.Code, response.Body.String())
	}

	services.DirectFiles = http.NotFoundHandler()
	response = httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), `data-files-url=`) {
		t.Fatalf("unconfigured direct files page = %d %s", response.Code, response.Body.String())
	}
}

func TestTransferPageExposesGoOwnedUploadTransportForSelectedHost(t *testing.T) {
	services := NewTestServices()
	services.DirectFiles = testDirectFiles{Handler: http.NotFoundHandler()}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/transfers?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `data-upload-url="/ws/v4/files?hostId=host-1"`) {
		t.Fatalf("direct transfer upload transport = %d %s", response.Code, response.Body.String())
	}
}

func TestTransferAndRemoteDesktopPagesLoadExistingRuntimes(t *testing.T) {
	services := NewTestServices()
	services.DirectFiles = testDirectFiles{Handler: http.NotFoundHandler()}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	for path, marker := range map[string]string{
		"/transfers?host=host-1":      `/static/js/production-upload-runtime.js`,
		"/remote-desktop?host=host-1": `/static/js/desktop-runtime.js`,
	} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		NewServer(services).ServeHTTP(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), marker) {
			t.Fatalf("%s = %d %s", path, response.Code, response.Body.String())
		}
		if strings.HasPrefix(path, "/remote-desktop") && (strings.Contains(response.Body.String(), "<iframe") || !strings.Contains(response.Body.String(), `data-desktop-screen`)) {
			t.Fatalf("remote desktop must be embedded in the production shell: %s", response.Body.String())
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/transfers?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	if strings.Contains(response.Body.String(), `class="layout"`) || !strings.Contains(response.Body.String(), "上传文件") {
		t.Fatalf("transfers page must use the production upload shell: %s", response.Body.String())
	}
}

func TestUploadRuntimesUseAcknowledgedWebSocketChunks(t *testing.T) {
	for _, name := range []string{"production-upload-runtime.js", "files-runtime.js"} {
		contents, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "js", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		source := string(contents)
		if !strings.Contains(source, "32 * 1024") || !strings.Contains(source, "upload.finalize") || !strings.Contains(source, "上传分块未确认") {
			t.Fatalf("%s must send bounded acknowledged chunks", name)
		}
	}
	uploadSource, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "js", "production-upload-runtime.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(uploadSource), "let mode = 'remote'") || !strings.Contains(string(uploadSource), "uploadRoot?.dataset.uploadUrl") {
		t.Fatal("production upload must default to the Go-owned selected-host transport")
	}
}

func TestProductionUploadDoesNotExposeUnconfiguredTargets(t *testing.T) {
	services := NewTestServices()
	services.DirectFiles = testDirectFiles{Handler: http.NotFoundHandler()}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/transfers?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, `data-mode="server" type="button" disabled`) || !strings.Contains(body, `data-mode="oss" type="button" disabled`) || !strings.Contains(body, `data-upload-url`) {
		t.Fatalf("upload page exposes an unavailable target: %d %s", response.Code, body)
	}
}

func TestProductionUploadRequiresAnAvailableFileTransport(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/transfers?host=host-1", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	response := httptest.NewRecorder()
	NewServer(services).ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, "当前主机未配置可用的文件传输通道") || strings.Contains(body, `id="fileInput"`) || strings.Contains(body, `data-v4-upload `) {
		t.Fatalf("unconfigured upload transport exposed controls: %d %s", response.Code, body)
	}
}

func TestPageRejectsExplicitUnauthorizedHostSelection(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member", Username: "member", Role: "member", Password: "password", Enabled: true})
	services := Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "windows", ConnectionMode: "agent", Enabled: true}, hosts.Host{ID: "linux", ConnectionMode: "agent", Enabled: true}), map[string][]string{"member": {"windows"}}), StaticDir: filepath.Join("web", "static")}
	session, _, err := services.Auth.Login(context.Background(), "member", "password")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/servers?host=linux", "/terminal?host=linux", "/files?host=linux", "/transfers?host=linux", "/remote-desktop?host=linux"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		NewServer(services).ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s = %d, want 403", path, response.Code)
		}
	}
}

func TestLegacyAssistantAndAgentRoutesRedirectToFormalConnect(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/ai", "/agents"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		NewServer(services).ServeHTTP(response, request)
		if response.Code != http.StatusFound || response.Header().Get("Location") != "/servers#/connect" {
			t.Fatalf("%s = %d location=%q", path, response.Code, response.Header().Get("Location"))
		}
	}
}

func testAgentRepository(t *testing.T, hostID, osName string) *agent.Repository {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	identity, _ := json.Marshal(protocol.Identity{OS: osName})
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = database.Exec(`INSERT INTO agents (agent_id,host_id,version,last_heartbeat_at,status,identity_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "agent-1", hostID, "test", now, "online", identity, now, now); err != nil {
		t.Fatal(err)
	}
	return agent.NewRepository(database)
}

func TestAgentRegistrationAndAuthenticatedMetricsEndpoint(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE agents (agent_id TEXT PRIMARY KEY,host_id TEXT NOT NULL UNIQUE,credential_hash TEXT,registration_hash TEXT,registration_expires_at TEXT,registration_used_at TEXT,version TEXT NOT NULL DEFAULT '',last_heartbeat_at TEXT,status TEXT NOT NULL DEFAULT 'waiting_registration',identity_json TEXT,latest_sample_json TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	services := NewTestServices()
	host := hosts.Host{ID: "agent-host", Name: "agent", ConnectionMode: "agent", Enabled: true}
	services.Hosts = hosts.NewAccessResolver(hosts.NewMemoryRepository(host), nil)
	services.Agents = agent.NewRepository(database)
	server := NewServer(services)
	unauthenticatedEnrollment := httptest.NewRequest(http.MethodPost, "/api/v4/agent/enrollment-token", nil)
	unauthenticatedResponse := httptest.NewRecorder()
	server.ServeHTTP(unauthenticatedResponse, unauthenticatedEnrollment)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous enrollment endpoint=%d", unauthenticatedResponse.Code)
	}
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	issue := httptest.NewRequest(http.MethodPost, "/api/v4/hosts/agent-host/agent/registration-token", nil)
	issue.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
	issued := httptest.NewRecorder()
	server.ServeHTTP(issued, issue)
	if issued.Code != http.StatusOK || strings.Contains(issued.Body.String(), "credential") {
		t.Fatalf("issue response=%d %s", issued.Code, issued.Body.String())
	}
	var tokenResponse struct {
		AgentID           string `json:"agentId"`
		RegistrationToken string `json:"registrationToken"`
	}
	if err := json.Unmarshal(issued.Body.Bytes(), &tokenResponse); err != nil || tokenResponse.AgentID == "" || tokenResponse.RegistrationToken == "" {
		t.Fatalf("decode issue: %#v %v", tokenResponse, err)
	}
	envelope := protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: "1.0", AgentID: tokenResponse.AgentID, HostID: host.ID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
	payload, _ := json.Marshal(protocol.RegisterRequest{Envelope: envelope, RegistrationToken: tokenResponse.RegistrationToken})
	register := httptest.NewRequest(http.MethodPost, "/agent/v4/register", strings.NewReader(string(payload)))
	register.Header.Set("Content-Type", "application/json")
	registered := httptest.NewRecorder()
	server.ServeHTTP(registered, register)
	if registered.Code != http.StatusOK {
		t.Fatalf("register response=%d %s", registered.Code, registered.Body.String())
	}
	var registrationResponse struct {
		Credential string `json:"credential"`
	}
	_ = json.Unmarshal(registered.Body.Bytes(), &registrationResponse)
	metricsPayload, _ := json.Marshal(protocol.MetricsRequest{Envelope: envelope, Sample: json.RawMessage(`{"capturedAt":"2026-08-15T00:00:00Z","hostname":"agent-host"}`)})
	metrics := httptest.NewRequest(http.MethodPost, "/agent/v4/metrics", strings.NewReader(string(metricsPayload)))
	metrics.Header.Set("Content-Type", "application/json")
	metrics.Header.Set("Authorization", "Agent "+registrationResponse.Credential)
	metricResponse := httptest.NewRecorder()
	server.ServeHTTP(metricResponse, metrics)
	if metricResponse.Code != http.StatusOK {
		t.Fatalf("metrics response=%d %s", metricResponse.Code, metricResponse.Body.String())
	}
	wrongScheme := httptest.NewRequest(http.MethodPost, "/agent/v4/metrics", strings.NewReader(string(metricsPayload)))
	wrongScheme.Header.Set("Content-Type", "application/json")
	wrongScheme.Header.Set("Authorization", "Bearer "+registrationResponse.Credential)
	rejected := httptest.NewRecorder()
	server.ServeHTTP(rejected, wrongScheme)
	if rejected.Code != http.StatusUnauthorized {
		t.Fatalf("wrong scheme=%d", rejected.Code)
	}
}

func NewTestServices() Services {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Name: "演示主机", Address: "192.168.64.125", Enabled: true})
	return Services{Auth: auth.NewService(store, time.Hour), Hosts: hosts.NewAccessResolver(repository, nil), HostManager: hosts.NewService(repository), StaticDir: filepath.Join("web", "static")}
}

func TestUnifiedShellPreservesPageRuntimeBindings(t *testing.T) {
	services := NewTestServices()
	session, _, err := services.Auth.Login(context.Background(), "admin", "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		path   string
		marker string
	}{
		{path: "/monitor?host=host-1", marker: `data-v4-monitor`},
		{path: "/host-operations?host=host-1", marker: `data-v4-operations`},
		{path: "/remote-desktop?host=host-1", marker: `data-v4-desktop`},
	} {
		request := httptest.NewRequest(http.MethodGet, item.path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		response := httptest.NewRecorder()
		NewServer(services).ServeHTTP(response, request)
		body := response.Body.String()
		if response.Code != http.StatusOK || !strings.Contains(body, item.marker) || strings.Count(body, "<main") != 1 || strings.Count(body, "</main>") != 1 {
			t.Fatalf("%s lost runtime binding: status=%d body=%s", item.path, response.Code, response.Body.String())
		}
	}
}

func TestStaticAssetsForceRevalidationAndHTMLNoStore(t *testing.T) {
	services := NewTestServices()
	services.StaticDir = filepath.Join("..", "..", "web", "static")
	server := NewServer(services)
	// static JS must force revalidation so redeploy never serves stale assets
	req := httptest.NewRequest(http.MethodGet, "/static/js/ai-runtime.js", nil)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("static=%d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("static Cache-Control=%q want no-cache", got)
	}
}
