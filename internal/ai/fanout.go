package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// task_fanout (plan A4): one sub-task on many hosts at once. Each host gets
// its own headless run with its own context, read-only tools and a share of
// the parent's budget; the parent conversation only receives a summary table.
// Sub-runs never change anything: the changes they would make come back as
// proposals, which the parent bundles into one approval with plan_submit.
const (
	fanoutToolName        = "task_fanout"
	fanoutMaxTargets      = 30
	fanoutMaxConcurrency  = 8
	fanoutDefaultParallel = 4
	fanoutDefaultBudget   = 60000
	fanoutTimeout         = 10 * time.Minute
)

// FanoutResult is one host's row in the summary table.
type FanoutResult struct {
	HostID    string           `json:"hostId"`
	Status    string           `json:"status"`
	Summary   string           `json:"summary,omitempty"`
	Issues    bool             `json:"issues"`
	Changes   []FanoutProposal `json:"proposedChanges,omitempty"`
	Error     string           `json:"error,omitempty"`
	Tokens    int64            `json:"tokens"`
	ElapsedMS int64            `json:"elapsedMs"`
}

// FanoutProposal is a change a sub-run would make, for the parent to bundle.
type FanoutProposal struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	Why       string         `json:"why,omitempty"`
}

const fanoutSuffix = `

（这是并行子任务中的一台主机，主机 ID：%s。只用只读工具，不做任何修改，只看这台主机。用 Markdown 简洁回答这台主机的情况；最后单独输出一个 json 代码块：{"summary":"一句话结论","issues":true 或 false,"changes":[{"tool":"修改工具名","arguments":{...},"why":"原因"}]}。changes 只列出确有证据、需要做的修改，没有就给空数组；arguments 要完整到可以直接执行，并包含 hostId。）`

var fanoutFacts = regexp.MustCompile("(?s)```json\\s*(\\{.*?\\})\\s*```")

// subRun runs one headless sub-task; tests replace it.
type fanoutRunner func(ctx context.Context, request TaskRequest) (TaskResult, error)

func (s *Service) fanoutTool(admin bool) LocalTool {
	return LocalTool{
		Name:     fanoutToolName,
		ReadOnly: true,
		Description: "把同一个只读子任务并行分发到多台主机（例如「检查所有主机的磁盘和证书」）。每台主机独立运行、各自取数据，只把汇总表返回给你，不会占满对话。" +
			"子任务不做修改：需要的修改会作为 proposedChanges 返回，" + func() string {
			if admin {
				return "你再用 plan_submit 把它们合成一张确认卡片（每台主机一步），由用户一次确认。"
			}
			return "把它们列给用户。"
		}() + "主机多于 2 台、每台要做同样检查时优先用它，而不是逐台调用工具。",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"hostIds":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": fmt.Sprintf("要检查的主机 ID，最多 %d 台", fanoutMaxTargets)},
			"task":        map[string]any{"type": "string", "description": "每台主机上要做的检查，写清什么情况算问题"},
			"concurrency": map[string]any{"type": "integer", "description": fmt.Sprintf("同时运行几台，默认 %d，最多 %d", fanoutDefaultParallel, fanoutMaxConcurrency)},
		}, "required": []string{"hostIds", "task"}},
		Run: func(ctx context.Context, call LocalCall) (any, error) {
			return s.runFanout(ctx, call, s.RunTask)
		},
	}
}

func (s *Service) runFanout(ctx context.Context, call LocalCall, run fanoutRunner) (any, error) {
	task := strings.TrimSpace(stringArgument(call.Arguments, "task"))
	if task == "" {
		return nil, errors.New("task is required")
	}
	targets := []string{}
	seen := map[string]bool{}
	raw, _ := call.Arguments["hostIds"].([]any)
	for _, value := range raw {
		id, _ := value.(string)
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("hostIds is required")
	}
	if len(targets) > fanoutMaxTargets {
		return nil, fmt.Errorf("at most %d hosts at once", fanoutMaxTargets)
	}
	parallel := fanoutDefaultParallel
	if value, ok := call.Arguments["concurrency"].(float64); ok && value >= 1 {
		parallel = int(value)
	}
	if parallel > fanoutMaxConcurrency {
		parallel = fanoutMaxConcurrency
	}
	parent := meterFrom(ctx)
	share := fanoutBudget(parent, len(targets))
	budget := share.tokens
	results := make([]FanoutResult, len(targets))
	slots := make(chan struct{}, parallel)
	var wait sync.WaitGroup
	for index, hostID := range targets {
		results[index] = FanoutResult{HostID: hostID, Status: "skipped"}
		// A host the AI may not touch is never reached, not even read.
		if err := s.CheckHostAccess(ctx, []string{hostID}, false); err != nil {
			results[index].Error = err.Error()
			parent.settle(share, nil, 0)
			continue
		}
		if budget <= 0 {
			results[index].Status, results[index].Error = "over_budget", "剩余预算不足，未启动巡检"
			continue
		}
		wait.Add(1)
		go func(index int, hostID string) {
			defer wait.Done()
			meter := share.newMeter()
			defer func() { parent.settle(share, meter, results[index].Tokens) }()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				results[index].Status, results[index].Error = "cancelled", ctx.Err().Error()
				return
			}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				results[index].Status, results[index].Error = "cancelled", ctx.Err().Error()
				return
			}
			// Each sub-run has a meter of its own, so its cap is its own.
			// ... and a request id of its own: sharing the parent's made every sub-run
			// fail with "AI request is already in progress".
			// Each host's run has its own meter and its own provider retry budget:
			// sharing the conversation's three retries let a few transient
			// provider errors under parallel load fail every host.
			detached := context.WithValue(context.WithValue(ctx, usageMeterKey{}, meter), providerRetryBudgetKey{}, (*providerRetryBudget)(nil))
			detached = WithRunWorkspaces(WithActiveWorkspace(detached, ""), nil)
			detached = context.WithValue(detached, workspaceOpenRequiredKey{}, false)
			subCtx, cancel := context.WithTimeout(WithRequestID(detached, fanoutRequestID(requestID(ctx), hostID)), fanoutTimeout)
			defer cancel()
			started := time.Now()
			chosen := modelChoiceFrom(ctx)
			meter.useBudgetModel(chosen.providerID, chosen.model)
			result, err := run(subCtx, TaskRequest{UserID: call.UserID, Role: call.Role, HostID: hostID, ProviderID: chosen.providerID, Model: chosen.model, Mode: ModeStandard, ContextType: "ai-fanout", Prompt: task + fmt.Sprintf(fanoutSuffix, hostID), MaxTokens: budget})
			results[index] = fanoutRow(hostID, result, err)
			if results[index].ElapsedMS == 0 {
				results[index].ElapsedMS = time.Since(started).Milliseconds()
			}
		}(index, hostID)
	}
	wait.Wait()
	var tokens int64
	counts := map[string]int{}
	proposals := 0
	for _, row := range results {
		tokens += row.Tokens
		counts[row.Status]++
		proposals += len(row.Changes)
	}
	out := map[string]any{"hosts": results, "total": len(results), "statusCounts": counts, "tokens": tokens, "tokenBudgetEach": budget}
	if proposals > 0 {
		out["note"] = "proposedChanges 尚未执行。需要执行时用 plan_submit 合成一张确认卡片，每台主机一步，用户确认后才会执行。"
	}
	return out, nil
}

// fanoutBudget reserves one share per fanout task.
func fanoutBudget(parent *usageMeter, hosts int) delegationShare {
	return parent.reserveDelegation(hosts, fanoutDefaultBudget)
}

func fanoutRow(hostID string, result TaskResult, err error) FanoutResult {
	row := FanoutResult{HostID: hostID, Status: "ok", Tokens: result.Tokens, ElapsedMS: result.ElapsedMS}
	content := result.Content
	if match := fanoutFacts.FindStringSubmatch(content); match != nil {
		var facts struct {
			Summary string           `json:"summary"`
			Issues  bool             `json:"issues"`
			Changes []FanoutProposal `json:"changes"`
		}
		if json.Unmarshal([]byte(match[1]), &facts) == nil {
			row.Summary, row.Issues = clipRunes(strings.TrimSpace(facts.Summary), 300), facts.Issues
			for _, change := range facts.Changes {
				if strings.TrimSpace(change.Tool) == "" || len(row.Changes) >= 5 {
					continue
				}
				if change.Arguments == nil {
					change.Arguments = map[string]any{}
				}
				// A proposal can only be about the host it came from.
				change.Arguments["hostId"] = hostID
				change.Why = clipRunes(change.Why, 200)
				row.Changes = append(row.Changes, change)
			}
		}
		content = strings.TrimSpace(strings.Replace(content, match[0], "", 1))
	}
	if row.Summary == "" {
		row.Summary = clipRunes(strings.TrimSpace(content), 300)
	}
	switch {
	case errors.Is(err, ErrRunBudget):
		row.Status, row.Error = "over_budget", "这台主机的子任务用完了分到的预算，结果可能不完整"
	case errors.Is(err, context.Canceled):
		row.Status, row.Error = "cancelled", "已取消"
	case errors.Is(err, context.DeadlineExceeded):
		row.Status, row.Error = "timeout", "这台主机的子任务超时"
	case err != nil:
		row.Status, row.Error = "failed", clipRunes(err.Error(), 300)
	case row.Issues:
		row.Status = "issues"
	}
	return row
}

// fanoutRequestID is a sub-run's request id: unique, and traceable to the
// request that started the fan-out.
type modelChoiceKey struct{}

type modelChoice struct{ providerID, model string }

// withModelChoice records the provider and model a conversation runs on, for
// runs it starts (fan-out sub-runs); without it they fell back to a default
// that may not exist and failed with "AI provider is unavailable".
func withModelChoice(ctx context.Context, providerID, model string) context.Context {
	return context.WithValue(ctx, modelChoiceKey{}, modelChoice{providerID: providerID, model: model})
}

func modelChoiceFrom(ctx context.Context) modelChoice {
	choice, _ := ctx.Value(modelChoiceKey{}).(modelChoice)
	return choice
}

func fanoutRequestID(parent, hostID string) string {
	id := "fanout-" + hostID + "-" + uuid.NewString()[:8]
	if parent != "" {
		id = parent + "/" + id
	}
	return id
}
