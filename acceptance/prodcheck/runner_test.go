package prodcheck

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type fakeDriver struct {
	observations    map[string]Observation
	tasks           map[string]TaskObservation
	stepErr         map[string]error
	taskErr         error
	cleanupErr      error
	retainOnCleanup bool
	remaining       map[string]bool
	blockExecute    bool
	cleaned         []ResourceRef
	executeCalls    int
	contexts        map[string]AcceptanceContext
}

const testRuntimeCommit = "98aea8229ca2035eea3d354bd4b80a045cd0bc73"

func (f *fakeDriver) Execute(ctx context.Context, c Case, execution AcceptanceContext) (Observation, error) {
	f.executeCalls++
	if f.blockExecute {
		<-ctx.Done()
		return Observation{}, ctx.Err()
	}
	if f.contexts == nil {
		f.contexts = map[string]AcceptanceContext{}
	}
	f.contexts[c.ID] = execution
	observation := f.observations[c.ID]
	if observation.RuntimeCommit == "" {
		observation.RuntimeCommit = execution.ExpectedRuntimeCommit
	}
	if observation.RuntimeVersion == "" {
		observation.RuntimeVersion = execution.ExpectedRuntimeVersion
	}
	if err := f.stepErr[c.ID]; err != nil {
		return observation, err
	}
	return observation, nil
}

func (f *fakeDriver) Task(_ context.Context, id string) (TaskObservation, error) {
	if f.taskErr != nil {
		return TaskObservation{}, f.taskErr
	}
	return f.tasks[id], nil
}

func (f *fakeDriver) Cleanup(_ context.Context, resource ResourceRef) error {
	f.cleaned = append(f.cleaned, resource)
	if f.cleanupErr == nil && !f.retainOnCleanup {
		if f.remaining == nil {
			f.remaining = make(map[string]bool)
		}
		f.remaining[resource.ID] = false
	}
	return f.cleanupErr
}

func (f *fakeDriver) Exists(_ context.Context, resource ResourceRef) (bool, error) {
	return f.remaining[resource.ID], nil
}

func TestBuildPlanSelectsOnlyRequestedModules(t *testing.T) {
	plan, err := BuildPlan([]Module{ModuleTerminal, ModuleFiles})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) == 0 {
		t.Fatal("selected modules produced no acceptance cases")
	}
	for _, c := range plan {
		if c.Module != ModuleTerminal && c.Module != ModuleFiles {
			t.Fatalf("unselected module included: %s", c.Module)
		}
	}
	if _, err := BuildPlan([]Module{"unknown"}); err == nil {
		t.Fatal("unknown module was accepted")
	}
}

func TestRunnerRequiresInjectedDriverAndDoesNotConnectByDefault(t *testing.T) {
	run := RunOptions{RunID: "run-1", SourceCommit: "abc123", Modules: []Module{ModuleTerminal}}
	report := (Runner{}).Run(context.Background(), run, nil)
	if report.ExecutionMode != "offline" || report.Status != StatusUnverified || len(report.Cases) == 0 {
		t.Fatalf("nil driver must create an offline unverified plan: %#v", report)
	}
	for _, result := range report.Cases {
		if result.Status != StatusUnverified || result.Observation != nil {
			t.Fatalf("offline plan executed or claimed a result: %#v", result)
		}
	}
}

func TestRunnerRequiresAndVerifiesRuntimeCommit(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleAuth})
	driver := &fakeDriver{observations: map[string]Observation{plan[0].ID: {Authenticated: true, LogoutRevoked: true, ReloginSucceeded: true}}}
	missing := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", Modules: []Module{ModuleAuth}}, driver)
	if missing.Status != StatusBlocked || driver.executeCalls != 0 {
		t.Fatalf("missing candidate identity reached execution: status=%s calls=%d", missing.Status, driver.executeCalls)
	}
	driver.observations[plan[0].ID] = Observation{RuntimeCommit: "different-candidate", Authenticated: true, LogoutRevoked: true, ReloginSucceeded: true}
	mismatch := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, Modules: []Module{ModuleAuth}}, driver)
	if mismatch.Cases[0].Status != StatusFail || !strings.Contains(mismatch.Cases[0].Error, "runtime identity") {
		t.Fatalf("different runtime candidate was accepted: %#v", mismatch.Cases[0])
	}
}

func TestRunnerAcceptsPermissionDenialOnlyForForbiddenAssertion(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleHostsCredentials})
	var forbidden Case
	for _, c := range plan {
		if c.Assertion == AssertionForbidden {
			forbidden = c
			break
		}
	}
	if forbidden.ID == "" {
		t.Fatal("host module lacks explicit authorization-boundary case")
	}
	driver := &fakeDriver{observations: map[string]Observation{
		forbidden.ID: {HostID: "host-1", ForbiddenHTTPStatus: 404, NoProtectedData: true},
	}}
	report := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "admin", HostID: "host-1", OtherUserID: "user-2", Modules: []Module{ModuleHostsCredentials}}, driver)
	for _, result := range report.Cases {
		if result.CaseID == forbidden.ID && result.Status != StatusPass {
			t.Fatalf("expected non-disclosing forbidden response to pass: %#v", result)
		}
	}
}

func TestRunnerFailsWhenTaskFailsAndNeverTreatsAcceptedAsSuccess(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleDocker})
	driver := &fakeDriver{observations: map[string]Observation{}}
	for _, c := range plan {
		driver.observations[c.ID] = Observation{HostID: "host-1", TaskID: "task-1", TaskOwnerUserID: "user-1"}
	}
	driver.tasks = map[string]TaskObservation{"task-1": {ID: "task-1", Status: "failed", OwnerUserID: "user-1", HostID: "host-1"}}
	report := (Runner{PollInterval: time.Millisecond}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, HostID: "host-1", ActorUserID: "user-1", Modules: []Module{ModuleDocker}}, driver)
	if report.Status == StatusPass {
		t.Fatal("task failure was reported as acceptance success")
	}
	for _, result := range report.Cases {
		if result.Status == StatusPass {
			t.Fatalf("failed task case passed: %#v", result)
		}
	}
}

func TestRunnerBoundsTaskPolling(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleDocker})
	driver := &fakeDriver{observations: map[string]Observation{}, tasks: map[string]TaskObservation{"task-1": {ID: "task-1", Status: "running", OwnerUserID: "user-1", HostID: "host-1"}}}
	for _, c := range plan {
		driver.observations[c.ID] = Observation{HostID: "host-1", TaskID: "task-1", TaskOwnerUserID: "user-1"}
	}
	report := (Runner{StepTimeout: 20 * time.Millisecond, PollInterval: time.Millisecond}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, HostID: "host-1", ActorUserID: "user-1", Modules: []Module{ModuleDocker}}, driver)
	if report.Status != StatusTimeout {
		t.Fatalf("nonterminal task did not time out: %#v", report)
	}
}

func TestRunnerReportsPermissionAndTransportFailures(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleTerminal})
	if len(plan) == 0 {
		t.Fatal("terminal plan is empty")
	}
	driver := &fakeDriver{stepErr: map[string]error{plan[0].ID: errors.New("403 forbidden")}}
	report := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1", ExpectedTerminalMarker: "marker", Modules: []Module{ModuleTerminal}}, driver)
	if report.Status != StatusFail || report.Cases[0].Status != StatusFail {
		t.Fatalf("unexpected operation failure was not surfaced: %#v", report)
	}
}

func TestRunnerPropagatesBoundedContextToDriver(t *testing.T) {
	driver := &fakeDriver{blockExecute: true}
	report := (Runner{StepTimeout: 5 * time.Millisecond}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, Modules: []Module{ModuleAuth}}, driver)
	if report.Cases[0].Status != StatusTimeout || driver.executeCalls != 1 {
		t.Fatalf("context-aware driver did not observe bounded deadline: %#v", report.Cases[0])
	}
}

func TestFailedOperationKeepsCreatedResourceInCleanupInventory(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleFiles})
	c := plan[0]
	resource := ResourceRef{RunID: "run-1", OwnerUserID: "user-1", Kind: "file", ID: "created-before-failure", CreatedByRun: true}
	driver := &fakeDriver{observations: map[string]Observation{c.ID: {Resources: []ResourceRef{resource}}}, stepErr: map[string]error{c.ID: errors.New("later step failed")}}
	report := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1", Modules: []Module{ModuleFiles}}, driver)
	if report.Cases[0].Status != StatusFail || len(report.Cases[0].Resources) != 1 || len(report.Resources) != 1 {
		t.Fatalf("partial failure lost created resource from cleanup ledger: %#v", report)
	}
}

func TestRunnerRejectsResourceWithoutExactActorOwnership(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleFiles})
	c := plan[0]
	resource := ResourceRef{RunID: "run-1", Kind: "file", ID: "unowned-file", CreatedByRun: true}
	driver := &fakeDriver{observations: map[string]Observation{c.ID: {HostID: "host-1", Resources: []ResourceRef{resource}}}}
	report := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1", Modules: []Module{ModuleFiles}}, driver)
	if report.Cases[0].Status != StatusFail || len(report.Resources) != 0 {
		t.Fatalf("resource without exact actor ownership entered cleanup inventory: %#v", report)
	}
}

func TestRunnerRequiresActualHostIdentityAndTerminalEvidence(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleTerminal})
	c := plan[0]
	driver := &fakeDriver{observations: map[string]Observation{c.ID: {
		HostID: "host-wrong", TerminalInput: "echo acceptance-marker", TerminalOutput: "acceptance-marker", ExitCode: 0, ExitCodeObserved: true, Resized: true, Reconnected: true,
	}}}
	report := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1", ExpectedTerminalMarker: "acceptance-marker", Modules: []Module{ModuleTerminal}}, driver)
	if report.Cases[0].Status != StatusFail {
		t.Fatalf("wrong host identity was accepted: %#v", report.Cases[0])
	}
	driver.observations[c.ID] = Observation{HostID: "host-1", TerminalInput: "echo acceptance-marker", TerminalOutput: "acceptance-marker", ExitCode: 0, ExitCodeObserved: true, Resized: true, Reconnected: true}
	report = (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1", ExpectedTerminalMarker: "acceptance-marker", Modules: []Module{ModuleTerminal}}, driver)
	if report.Cases[0].Status != StatusPass {
		t.Fatalf("complete terminal evidence did not pass: %#v", report.Cases[0])
	}
}

func TestRunnerRequiresExactSoftwareVersionAndTaskHost(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleSoftware})
	c := plan[0]
	driver := &fakeDriver{
		observations: map[string]Observation{c.ID: {HostID: "host-1", TaskID: "task-1", ActualVersion: "2.0.1", HealthCheckPassed: true}},
		tasks:        map[string]TaskObservation{"task-1": {ID: "task-1", Status: "success", OwnerUserID: "user-1", HostID: "host-2"}},
	}
	options := RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1", ExpectedSoftwareVersion: "2.0.0", Modules: []Module{ModuleSoftware}}
	report := (Runner{PollInterval: time.Millisecond}).Run(context.Background(), options, driver)
	if report.Cases[0].Status != StatusFail {
		t.Fatalf("wrong-host or wrong-version software task passed: %#v", report.Cases[0])
	}
	driver.tasks["task-1"] = TaskObservation{ID: "task-1", Status: "success", OwnerUserID: "user-1", HostID: "host-1"}
	report = (Runner{PollInterval: time.Millisecond}).Run(context.Background(), options, driver)
	if report.Cases[0].Status != StatusFail || !strings.Contains(report.Cases[0].Error, "requested version") {
		t.Fatalf("silent version substitution was not rejected: %#v", report.Cases[0])
	}
}

func TestAcceptanceAssertionsAcceptCompleteObservedResults(t *testing.T) {
	now := time.Now().UTC()
	options := RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, RuntimeVersion: "v1.1-test", ActorUserID: "user-1", HostID: "host-1", OtherUserID: "user-2", ExpectedTerminalMarker: "marker", TunnelRouteID: "route-1", ExpectedSoftwareVersion: "1.2.3"}
	cases, err := BuildPlan([]Module{ModuleAuth, ModuleHostsCredentials, ModuleTerminal, ModuleFiles, ModuleDocker, ModuleTunnel, ModuleMonitoring, ModuleTasks, ModuleTransfers, ModuleSoftware, ModuleAI})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		got := Observation{HostID: "host-1", CredentialOwnerUserID: "user-1", HostAccessAllowed: true, TaskOwnerUserID: "user-1", TaskStatus: "success", Authenticated: true, LogoutRevoked: true, ReloginSucceeded: true, CredentialMetadataOnly: true, ForbiddenHTTPStatus: 403, NoProtectedData: true, TerminalInput: "echo marker", TerminalOutput: "marker", ExitCode: 0, ExitCodeObserved: true, Resized: true, Reconnected: true, ExpectedFileSHA256: strings.Repeat("a", 64), DownloadedFileSHA256: strings.Repeat("a", 64), FileContentMatches: true, FileEditPersisted: true, Lifecycle: []string{"created", "logs-read", "stopped", "started", "restarted", "removed"}, ContainerStateChecks: []ContainerStateCheck{{"create", "created"}, {"stop", "exited"}, {"start", "running"}, {"restart", "running"}, {"remove", "absent"}}, ContainerRemoved: true, TunnelID: "tunnel-1", TunnelRouteID: "route-1", TargetHostID: "host-1", UsedTunnel: true, SampleTime: now, MetricUnits: map[string]string{"cpu": "%", "memory": "bytes", "disk": "bytes", "network": "bytes/s"}, MetricComparisonHostID: "host-1", MetricComparisonPassed: true, ActualVersion: "1.2.3", HealthCheckPassed: true, ToolExecuted: true, ToolName: "host.cpu.read", ToolReadOnly: true, ToolHostID: "host-1", ToolResultHostID: "host-1", ToolFactMatched: true, ToolEvidenceSHA256: strings.Repeat("a", 64), ExpectedTransferSHA256: strings.Repeat("b", 64), TransferSHA256: strings.Repeat("b", 64), Progress: 100}
		if err := validateObservation(c, options, got, now, 5*time.Minute); err != nil {
			t.Errorf("complete evidence rejected for %s: %v", c.ID, err)
		}
	}
}

func TestMonitoringRequiresFreshSampleAndTargetComparison(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleMonitoring})
	options := RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1"}
	now := time.Now().UTC()
	got := Observation{SampleTime: now.Add(-6 * time.Minute), MetricUnits: map[string]string{"cpu": "%", "memory": "bytes", "disk": "bytes", "network": "bytes/s"}, MetricComparisonHostID: "host-1", MetricComparisonPassed: true}
	if err := validateObservation(plan[0], options, got, now, 5*time.Minute); err == nil {
		t.Fatal("stale monitoring sample was accepted")
	}
	got.SampleTime = now
	got.MetricComparisonHostID = "host-other"
	if err := validateObservation(plan[0], options, got, now, 5*time.Minute); err == nil {
		t.Fatal("metrics compared against another host were accepted")
	}
}

func TestFileAndTransferRejectMalformedSHA256Values(t *testing.T) {
	cases := []struct {
		module Module
		got    Observation
	}{
		{ModuleFiles, Observation{ExpectedFileSHA256: "sha256-a", DownloadedFileSHA256: "sha256-a", FileContentMatches: true, FileEditPersisted: true}},
		{ModuleTransfers, Observation{ExpectedTransferSHA256: "sha256-transfer", TransferSHA256: "sha256-transfer", TaskStatus: "success", Progress: 100}},
	}
	for _, test := range cases {
		plan, err := BuildPlan([]Module{test.module})
		if err != nil {
			t.Fatal(err)
		}
		if err := validateObservation(plan[0], RunOptions{}, test.got, time.Now().UTC(), 5*time.Minute); err == nil {
			t.Errorf("%s accepted a non-SHA256 digest", test.module)
		}
	}
}

func TestDockerRequiresStateReadback(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleDocker})
	got := Observation{Lifecycle: []string{"created", "logs-read", "stopped", "started", "restarted", "removed"}, ContainerRemoved: true}
	if err := validateObservation(plan[0], RunOptions{HostID: "host-1"}, got, time.Now().UTC(), 5*time.Minute); err == nil {
		t.Fatal("Docker lifecycle without actual state readback was accepted")
	}
}

func TestCleanupRequiresExplicitApprovalAndRunOwnership(t *testing.T) {
	driver := &fakeDriver{}
	resource := ResourceRef{RunID: "run-1", OwnerUserID: "user-1", Kind: "container", ID: "sp-accept-run-1", CreatedByRun: true}
	blocked := CleanupRun(context.Background(), driver, "run-1", "user-1", []ResourceRef{resource}, false)
	if len(driver.cleaned) != 0 || blocked[0].Status != StatusUnverified {
		t.Fatalf("cleanup ran without approval: cleaned=%v results=%v", driver.cleaned, blocked)
	}
	foreign := CleanupRun(context.Background(), driver, "run-1", "user-1", []ResourceRef{{RunID: "other-run", OwnerUserID: "user-1", Kind: "container", ID: "business", CreatedByRun: true}}, true)
	if len(driver.cleaned) != 0 || foreign[0].Status != StatusBlocked {
		t.Fatalf("foreign resource was eligible for cleanup: cleaned=%v results=%v", driver.cleaned, foreign)
	}
	wrongOwner := CleanupRun(context.Background(), driver, "run-1", "user-1", []ResourceRef{{RunID: "run-1", OwnerUserID: "user-2", Kind: "container", ID: "other-user-resource", CreatedByRun: true}}, true)
	if len(driver.cleaned) != 0 || wrongOwner[0].Status != StatusBlocked {
		t.Fatalf("another user's resource was eligible for cleanup: cleaned=%v results=%v", driver.cleaned, wrongOwner)
	}
	result := CleanupRun(context.Background(), driver, "run-1", "user-1", []ResourceRef{resource}, true)
	if len(driver.cleaned) != 1 || result[0].Status != StatusPass {
		t.Fatalf("explicitly approved owned resource did not clean: %#v", result)
	}
}

func TestCleanupRequiresReadbackAbsence(t *testing.T) {
	driver := &fakeDriver{retainOnCleanup: true, remaining: map[string]bool{"container-1": true}}
	resource := ResourceRef{RunID: "run-1", OwnerUserID: "user-1", Kind: "container", ID: "container-1", CreatedByRun: true}
	result := CleanupRun(context.Background(), driver, "run-1", "user-1", []ResourceRef{resource}, true)
	if result[0].Status != StatusFail || result[0].Error != "resource still exists after cleanup" {
		t.Fatalf("cleanup was reported successful without absence readback: %#v", result[0])
	}
}

func TestCleanupFailureIsRecorded(t *testing.T) {
	driver := &fakeDriver{cleanupErr: errors.New("cleanup denied")}
	result := CleanupRun(context.Background(), driver, "run-1", "user-1", []ResourceRef{{RunID: "run-1", OwnerUserID: "user-1", Kind: "file", ID: "test-file", CreatedByRun: true}}, true)
	if result[0].Status != StatusFail || !strings.Contains(result[0].Error, "cleanup denied") {
		t.Fatalf("cleanup exception was hidden: %#v", result)
	}
}

func TestEvidenceRedactsSecretsAndBoundsStrings(t *testing.T) {
	var out strings.Builder
	report := Report{ExecutionMode: "offline", Status: StatusUnverified, Cases: []CaseResult{{CaseID: "x", Status: StatusFail, Error: "Authorization: Bearer very-secret", Observation: map[string]any{
		"apiKey": "key-secret", "sessionId": "safe-session-id", "url": "https://user:password@example.test/path?token=query-secret", "message": "provider error password=message-secret sk-test-0123456789abcdefghijkl", "proseURL": "request failed https://example.test/path?code=url-code-secret&sig=url-signature-secret wss://example.test/socket?ticket=websocket-ticket-secret", "cookie": "Set-Cookie: panel_v4_session=cookie-secret; Path=/", "privateKey": "-----BEGIN PRIVATE KEY-----fake-private-material-----END PRIVATE KEY-----", "jwt": "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyIn0.signaturepayloadvalue", "long": strings.Repeat("x", maxEvidenceString+30),
	}}}}
	if err := WriteEvidence(&out, report); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, secret := range []string{"very-secret", "key-secret", "query-secret", "message-secret", "url-code-secret", "url-signature-secret", "websocket-ticket-secret", "cookie-secret", "fake-private-material", "user:password@example.test", "sk-test-0123456789abcdefghijkl", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyIn0.signaturepayloadvalue"} {
		if strings.Contains(text, secret) {
			t.Fatalf("evidence leaked %q: %s", secret, text)
		}
	}
	if !strings.Contains(text, "safe-session-id") {
		t.Fatal("non-secret session identifier was redacted")
	}
	if strings.Contains(text, strings.Repeat("x", maxEvidenceString+1)) {
		t.Fatal("evidence string was not bounded")
	}
}

func TestRunnerBlocksMissingExecutionIdentityBeforeCallingDriver(t *testing.T) {
	driver := &fakeDriver{}
	report := (Runner{}).Run(context.Background(), RunOptions{RunID: "run-1", RuntimeCommit: testRuntimeCommit, Modules: []Module{ModuleTerminal}}, driver)
	if report.Cases[0].Status != StatusBlocked || driver.executeCalls != 0 {
		t.Fatalf("missing host identity reached executor: status=%s calls=%d", report.Cases[0].Status, driver.executeCalls)
	}
}

func TestDriverReceivesRunAndTargetBindingWithoutSecrets(t *testing.T) {
	plan, _ := BuildPlan([]Module{ModuleDocker})
	c := plan[0]
	driver := &fakeDriver{observations: map[string]Observation{c.ID: {HostID: "host-1", TaskID: "task-1"}}, tasks: map[string]TaskObservation{"task-1": {ID: "task-1", Status: "failed", OwnerUserID: "user-1", HostID: "host-1"}}}
	options := RunOptions{RunID: "run/one", RuntimeCommit: testRuntimeCommit, ActorUserID: "user-1", HostID: "host-1", Modules: []Module{ModuleDocker}}
	_ = (Runner{PollInterval: time.Millisecond}).Run(context.Background(), options, driver)
	got := driver.contexts[c.ID]
	if got.RunID != "run/one" || got.ExpectedRuntimeCommit != testRuntimeCommit || got.ActorUserID != "user-1" || got.HostID != "host-1" || got.ResourceName != "sp-accept-container-run-one" {
		t.Fatalf("execution was not bound to this run and target: %#v", got)
	}
}

func TestWriteEvidencePropagatesSinkFailure(t *testing.T) {
	err := WriteEvidence(failingWriter{}, Report{})
	if err == nil {
		t.Fatal("evidence sink failure was ignored")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
