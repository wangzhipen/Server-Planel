package ai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type stubRunEngine struct {
	notes   []string
	confirm func(token string) (any, error)
	client  func(userID, conversationID string, results []core.ClientToolResult) (string, []string, int)
}

func (e *stubRunEngine) ClientResults(userID, conversationID string, results []core.ClientToolResult) (string, []string, int) {
	if e.client == nil {
		return "", nil, 0
	}
	return e.client(userID, conversationID, results)
}

func (e *stubRunEngine) StartRun(context.Context, string, string, string, func(error) []byte, func(context.Context, io.Writer) error) (*core.Run, error) {
	return nil, nil
}
func (e *stubRunEngine) FindRun(string, string) (*core.Run, error) { return nil, nil }
func (e *stubRunEngine) CancelRun(string, string) error            { return nil }
func (e *stubRunEngine) Interject(string, string, string, bool, string) (core.Interjection, error) {
	return core.Interjection{}, nil
}
func (e *stubRunEngine) Interjections(string, string) ([]core.Interjection, error) { return nil, nil }
func (e *stubRunEngine) WithdrawInterjection(string, string, string) error         { return nil }
func (e *stubRunEngine) ActiveRuns(string, string) []core.RunView                  { return nil }
func (e *stubRunEngine) StartRecordedRun(context.Context, core.RunMeta, bool, func(error) []byte, func(context.Context, io.Writer) error) (*core.Run, error) {
	return nil, nil
}
func (e *stubRunEngine) PauseRun(string, string) error                  { return nil }
func (e *stubRunEngine) WakeProviderPause(string, string) (bool, error) { return false, nil }
func (e *stubRunEngine) StoredRun(context.Context, string, string) (core.RunRecord, []core.RunStep, error) {
	return core.RunRecord{}, nil, nil
}
func (e *stubRunEngine) RunHistory(context.Context, string, int) ([]core.RunRecord, error) {
	return nil, nil
}
func (e *stubRunEngine) ResumeRequest(context.Context, string, string) (core.RunRecord, core.ChatRequest, error) {
	return core.RunRecord{}, core.ChatRequest{}, nil
}
func (e *stubRunEngine) RecoverRuns(context.Context) ([]core.RunRecord, []core.RunRecord, error) {
	return nil, nil, nil
}
func (e *stubRunEngine) CurrentRole(context.Context, string) (string, error) { return "", nil }
func (e *stubRunEngine) Changes(context.Context, string, string, int) ([]core.ChangeRecord, error) {
	return nil, nil
}
func (e *stubRunEngine) UndoChangeByID(context.Context, string, string, string) (core.ChangeRecord, any, error) {
	return core.ChangeRecord{}, nil, nil
}
func (e *stubRunEngine) Change(context.Context, string, string) (core.ChangeRecord, error) {
	return core.ChangeRecord{}, nil
}
func (e *stubRunEngine) ConfirmMCPAction(_ context.Context, _, _, _, _, token string) (any, error) {
	return e.confirm(token)
}
func (e *stubRunEngine) RunLocalTool(context.Context, string, string, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (e *stubRunEngine) AppendNote(_ context.Context, _, _, _, content string) error {
	e.notes = append(e.notes, content)
	return nil
}
func (e *stubRunEngine) SaveReport(_ context.Context, report core.Report) (core.Report, error) {
	return report, nil
}

func TestRunConfirmedPutsEveryResultInOneTurn(t *testing.T) {
	engine := &stubRunEngine{confirm: func(token string) (any, error) {
		if token == "bad" {
			return nil, errors.New("disk full")
		}
		return map[string]any{"output": "fine"}, nil
	}}
	input := core.ChatRequest{ConversationID: "c1", ConfirmActions: []core.ChatConfirm{
		{Token: "good", Source: "mcp", NoteOK: "已执行：写文件", NoteFailed: "执行失败：写文件"},
		{Token: "bad", Source: "mcp", NoteOK: "已执行：重启", NoteFailed: "执行失败：重启"},
	}}
	var output bytes.Buffer
	proceed, err := (&Service{}).runConfirmed(context.Background(), engine, hosts.User{ID: "u1"}, &input, &output)
	if err != nil || !proceed {
		t.Fatalf("proceed %v err %v", proceed, err)
	}
	if len(input.ConfirmActions) != 0 || len(input.Messages) != 1 {
		t.Fatalf("input: %+v", input)
	}
	content := input.Messages[0].Content
	for _, want := range []string{"[操作结果] 已执行：写文件", "fine", "[操作结果] 执行失败：重启", "disk full", "不要原样重试"} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %q in %q", want, content)
		}
	}
	for _, want := range []string{`"type":"action_started","token":"good"`, `"status":"success"`, `"status":"failed"`} {
		if !strings.Contains(strings.ReplaceAll(output.String(), `"token":"good","type":"action_started"`, `"type":"action_started","token":"good"`), want) {
			t.Fatalf("missing %s in %s", want, output.String())
		}
	}
}

func TestRunConfirmedStopKeepsWhatRan(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	engine := &stubRunEngine{confirm: func(string) (any, error) {
		cancel()
		return nil, ctx.Err()
	}}
	input := core.ChatRequest{ConversationID: "c1", ConfirmActions: []core.ChatConfirm{{Token: "a", Source: "mcp", NoteFailed: "执行失败：长命令"}, {Token: "b", Source: "mcp"}}}
	var output bytes.Buffer
	proceed, err := (&Service{}).runConfirmed(ctx, engine, hosts.User{ID: "u1"}, &input, &output)
	if proceed || !errors.Is(err, context.Canceled) {
		t.Fatalf("proceed %v err %v", proceed, err)
	}
	if len(engine.notes) != 1 || !strings.Contains(engine.notes[0], "用户中止了执行") {
		t.Fatalf("notes: %v", engine.notes)
	}
	if strings.Contains(output.String(), `"token":"b"`) {
		t.Fatalf("nothing runs after a stop: %s", output.String())
	}
}

func TestDiagnosticPromptAsksForFindingsNotAdvice(t *testing.T) {
	for _, kind := range []string{"host", "logs", "performance", "network", "security", "website", "database", "workflow"} {
		prompt := diagnosticPrompt(kind, "nginx", "为什么慢")
		if !strings.Contains(prompt, "没有发现问题") || !strings.Contains(prompt, "最多 3 条") {
			t.Fatalf("%s: %s", kind, prompt)
		}
		if strings.Contains(prompt, "输出四个") || strings.Contains(prompt, "输出：") {
			t.Fatalf("%s still demands fixed sections: %s", kind, prompt)
		}
	}
}
