package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestFollowRun(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"tool.started","toolName":"ws_read"}`, "",
		`data: {"type":"tool_result","toolName":"ws_read","status":"success"}`, "",
		`: v8-flush`, "",
		`data: {"type":"delta","content":"All tests pass."}`, "",
		`data: {"type":"run.result","status":"done","content":"All tests pass.","tokens":1200}`, "",
	}, "\n")
	var out, progress bytes.Buffer
	if err := followRun(strings.NewReader(stream), &out, &progress, false); err != nil {
		t.Fatal(err)
	}
	if out.String() != "All tests pass.\n" || !strings.Contains(progress.String(), "› ws_read") {
		t.Fatalf("out %q progress %q", out.String(), progress.String())
	}
	out.Reset()
	if err := followRun(strings.NewReader(stream), &out, &progress, true); err != nil || !strings.Contains(out.String(), `"tokens": 1200`) || strings.Contains(out.String(), "All tests pass.\n{") {
		t.Fatalf("json: %v %s", err, out.String())
	}
	over := `data: {"type":"run.result","status":"over_budget","error":"limit"}` + "\n\n"
	var notDone errRunNotDone
	if err := followRun(strings.NewReader(over), &out, &progress, false); !errors.As(err, &notDone) || notDone.status != "over_budget" {
		t.Fatalf("over budget: %v", err)
	}
	if err := followRun(strings.NewReader(`data: {"type":"delta","content":"x"}`+"\n\n"), &out, &progress, false); err == nil {
		t.Fatal("no result accepted")
	}
	if err := aiCommand([]string{"run", "--url", "https://p", "task"}, strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "PANEL_AI_TOKEN") {
		t.Fatalf("no token: %v", err)
	}
}
