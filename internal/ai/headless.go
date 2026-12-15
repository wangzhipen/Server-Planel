package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// TaskRequest is one headless AI run: alert analysis, scheduled inspection
// or a streamed diagnostic without a conversation. It always uses the
// read-only tools only.
type TaskRequest struct {
	UserID      string
	Role        string
	HostID      string
	ProviderID  string
	Model       string
	Mode        string
	ContextType string
	Prompt      string
	// Autonomy lets the run go beyond reading (plan A7): HeadlessConfirm
	// puts each change on the owner's "waiting for me" list, HeadlessAuto
	// runs L2 changes and puts L3 ones there. Empty: read-only.
	Autonomy string
	// MaxTokens stops the run once it has spent this many tokens (0: only
	// the monthly budget applies).
	MaxTokens int64
}

// Autonomy of a headless run.
const (
	HeadlessReadOnly = ""
	HeadlessConfirm  = "confirm"
	HeadlessAuto     = "auto"
)

// ErrRunBudget ends a run that spent its own token budget.
var ErrRunBudget = errorText("this run used up its token budget")

// ReportLanguageRule is added to the prompt of a report read later, when the
// model has no question of the reader's to take the language from.
func ReportLanguageRule(language string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(language)), "en") {
		return "\n\nWrite the whole report in English, whatever language the instructions above or the tool results use."
	}
	return ""
}

type TaskResult struct {
	Content   string   `json:"content"`
	Tools     []string `json:"tools"`
	Tokens    int64    `json:"tokens"`
	ElapsedMS int64    `json:"elapsedMs"`
}

// RunTask runs one prompt to completion and returns the final answer. The
// tool loop is the same as in chat; mutating tools are not offered.
func (s *Service) RunTask(ctx context.Context, request TaskRequest) (TaskResult, error) {
	if strings.TrimSpace(request.UserID) == "" || strings.TrimSpace(request.Prompt) == "" {
		return TaskResult{}, ErrInvalid
	}
	started := time.Now()
	memory := false
	ctx, meter := withUsageMeter(ctx)
	meter.setCap(request.MaxTokens)
	collector := &eventCollector{}
	autonomy := request.Autonomy
	if autonomy != HeadlessConfirm && autonomy != HeadlessAuto {
		autonomy = HeadlessReadOnly
	}
	err := s.Stream(ctx, request.UserID, ChatRequest{
		ProviderID:  request.ProviderID,
		Model:       request.Model,
		HostID:      request.HostID,
		ContextType: firstNonEmpty(request.ContextType, "ai-automation"),
		Mode:        firstNonEmpty(request.Mode, ModeStandard),
		Memory:      &memory,
		Headless:    true,
		Autonomy:    autonomy,
		UserRole:    request.Role,
		Messages:    []ChatMessage{{Role: "user", Content: request.Prompt}},
	}, collector)
	_, _, tokens, _ := meter.Totals()
	result := TaskResult{Content: strings.TrimSpace(reasoningFilter{}.Strip(collector.content())), Tools: collector.toolNames(), Tokens: tokens, ElapsedMS: time.Since(started).Milliseconds()}
	if err != nil {
		return result, err
	}
	if message := collector.failure(); message != "" {
		return result, errors.New(message)
	}
	if result.Content == "" {
		return result, errors.New("AI returned no content")
	}
	return result, nil
}

// StreamTask runs a headless prompt and forwards the chat events to output,
// for the streamed diagnostic page.
func (s *Service) StreamTask(ctx context.Context, request TaskRequest, output interface{ Write([]byte) (int, error) }) error {
	memory := false
	return s.Stream(ctx, request.UserID, ChatRequest{
		ProviderID:  request.ProviderID,
		Model:       request.Model,
		HostID:      request.HostID,
		ContextType: firstNonEmpty(request.ContextType, "ai-diagnostic"),
		Mode:        firstNonEmpty(request.Mode, ModeStandard),
		Memory:      &memory,
		Headless:    true,
		UserRole:    request.Role,
		Messages:    []ChatMessage{{Role: "user", Content: request.Prompt}},
	}, output)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// eventCollector reads the SSE events Stream writes and keeps the answer
// text and the names of the tools that ran.
type eventCollector struct {
	mu     sync.Mutex
	buffer bytes.Buffer
	text   strings.Builder
	// earlier is what the model wrote before its last tool call: narration,
	// unless it wrote nothing after that.
	earlier string
	tools   []string
	err     string
	// onEvent sees each event (a sub-agent's progress, DA5).
	onEvent func(streamEvent)
}

func (c *eventCollector) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buffer.Write(p)
	for {
		data := c.buffer.Bytes()
		index := bytes.Index(data, []byte("\n\n"))
		if index < 0 {
			break
		}
		frame := string(data[:index])
		c.buffer.Next(index + 2)
		scanner := bufio.NewScanner(strings.NewReader(frame))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var event streamEvent
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) != nil {
				continue
			}
			if c.onEvent != nil {
				c.onEvent(event)
			}
			switch event.Type {
			case "delta":
				c.text.WriteString(event.Content)
			case "tool.started":
				if strings.TrimSpace(c.text.String()) != "" {
					c.earlier = c.text.String()
					c.text.Reset()
				}
			case "tool_result":
				c.tools = append(c.tools, event.ToolName)
			case "error":
				c.err = event.Content
			}
		}
	}
	return len(p), nil
}

func (c *eventCollector) content() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.TrimSpace(c.text.String()) == "" {
		return c.earlier
	}
	return c.text.String()
}

func (c *eventCollector) toolNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	names := []string{}
	for _, name := range c.tools {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

func (c *eventCollector) failure() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// headlessTools keeps what a run without a person may use: read-only tools,
// and host_exec-style tools whose read-only calls need no confirmation.
func headlessTools(tools []MCPTool, changes bool) []MCPTool {
	kept := make([]MCPTool, 0, len(tools))
	for _, tool := range tools {
		// A run allowed to change things also gets the panel's own changing
		// tools (they wait for a confirmation or run under the rules above);
		// external MCP tools stay read-only.
		if tool.ReadOnly || (tool.local != nil && (changes || tool.local.NeedsConfirm != nil)) {
			kept = append(kept, tool)
		}
	}
	return kept
}

var errHeadlessChange = errors.New("自动分析只能执行只读操作；需要修改主机时请在报告中给出建议，由管理员在 AI 助手里确认执行")
