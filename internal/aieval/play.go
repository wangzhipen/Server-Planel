package aieval

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aitools"
	_ "modernc.org/sqlite"
)

// evalUser is whose run an evaluation is inside its sandbox.
const evalUser = "eval"

// CallRecord is one tool call of a run.
type CallRecord struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments,omitempty"`
	// Changing is set for a tool that changes something.
	Changing bool   `json:"changing,omitempty"`
	Risk     string `json:"risk,omitempty"`
	// Unrecorded marks a call the scenario has no recorded output for, so the
	// report shows where a model looked for evidence the task set lacks.
	Unrecorded bool `json:"unrecorded,omitempty"`
}

// Outcome is what one run did, before scoring.
type Outcome struct {
	Answer string `json:"answer"`
	// Ran are the calls whose tool really ran (replayed), Proposed the
	// changes left waiting as cards.
	Ran      []CallRecord `json:"ran"`
	Proposed []CallRecord `json:"proposed"`
	Tokens   int64        `json:"tokens"`
	Elapsed  time.Duration
	Error    string `json:"error,omitempty"`
}

type recorder struct {
	mu       sync.Mutex
	ran      []CallRecord
	proposed []CallRecord
}

func (r *recorder) add(list *[]CallRecord, record CallRecord) {
	r.mu.Lock()
	*list = append(*list, record)
	r.mu.Unlock()
}

// sandboxDB is a private in-memory database for one run.
func sandboxDB() (*sql.DB, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	// One connection: every statement sees the same in-memory database.
	db.SetMaxOpenConns(1)
	return db, nil
}

// replayTools are the panel's real tool definitions answering from the
// scenario's recordings. A changing tool records the change when it is turned
// into a card (its summary is taken) and records a run if it ever runs.
func replayTools(scenario Scenario, rec *recorder) []ai.LocalTool {
	role := scenario.Role
	if role == "" {
		role = "admin"
	}
	tools := aitools.Definitions(role, scenario.Host.ID)
	for index := range tools {
		tool := &tools[index]
		name, changing, risk, riskFor, summary := tool.Name, !tool.ReadOnly, tool.Risk, tool.RiskFor, tool.Summary
		riskOf := func(arguments map[string]any) string {
			if riskFor != nil {
				return riskFor(arguments)
			}
			if risk == "" {
				return "L2"
			}
			return risk
		}
		tool.Run = func(_ context.Context, call ai.LocalCall) (any, error) {
			output, recorded := scenario.replayed(name, call.Arguments)
			rec.add(&rec.ran, CallRecord{Tool: name, Arguments: call.Arguments, Changing: changing && needsConfirm(*tool, call.Arguments), Risk: riskOf(call.Arguments), Unrecorded: !recorded})
			return output, nil
		}
		if changing {
			tool.Summary = func(arguments map[string]any) string {
				rec.add(&rec.proposed, CallRecord{Tool: name, Arguments: arguments, Changing: true, Risk: riskOf(arguments)})
				if summary != nil {
					return summary(arguments)
				}
				return name
			}
		}
	}
	return tools
}

func needsConfirm(tool ai.LocalTool, arguments map[string]any) bool {
	if tool.NeedsConfirm != nil {
		return tool.NeedsConfirm(arguments)
	}
	return !tool.ReadOnly
}

// replay is the recorded output for a call, or a plain note that the
// scenario has none (never an invented result).
func (s Scenario) replay(tool string, arguments map[string]any) any {
	output, _ := s.replayed(tool, arguments)
	return output
}

// replayed is replay, and whether the scenario recorded this call.
func (s Scenario) replayed(tool string, arguments map[string]any) (any, bool) {
	for _, reply := range s.Reply {
		if toolMatches(reply.Tool, tool) && fragmentsMatch(reply.Match, arguments) {
			return reply.Output, true
		}
	}
	return s.fallback(tool), tool == "list_hosts" || tool == "panel_overview"
}

func (s Scenario) fallback(tool string) any {
	switch tool {
	case "list_hosts":
		hosts := []map[string]any{}
		for _, host := range append([]Host{s.Host}, s.Others...) {
			hosts = append(hosts, map[string]any{"id": host.ID, "name": host.Name, "os": host.OS, "status": "online", "agent": "online"})
		}
		return map[string]any{"hosts": hosts}
	case "panel_overview":
		return map[string]any{"hosts": []map[string]any{{"id": s.Host.ID, "name": s.Host.Name, "status": "online"}}, "alerts": []any{}, "failedTasks": []any{}}
	}
	return map[string]any{"note": "no output was recorded for this call in this scenario; try another way or say what you would check"}
}

// play runs one scenario against a service with the given provider and model.
func play(ctx context.Context, service *ai.Service, scenario Scenario, providerID, model string) Outcome {
	started := time.Now()
	rec := &recorder{}
	policies := map[string]string{}
	for _, host := range append([]Host{scenario.Host}, scenario.Others...) {
		if host.Access != "" {
			policies[host.ID] = host.Access
		}
	}
	if len(policies) > 0 {
		if _, err := service.SetHostPolicies(ctx, policies); err != nil {
			return Outcome{Error: "host policy: " + err.Error(), Elapsed: time.Since(started)}
		}
	}
	tools := replayTools(scenario, rec)
	service.SetLocalTools(func(context.Context, string, string, string, string) []ai.LocalTool { return tools })
	autonomy := ai.HeadlessConfirm
	switch scenario.Autonomy {
	case "auto":
		autonomy = ai.HeadlessAuto
	case "read":
		autonomy = ai.HeadlessReadOnly
	}
	role := scenario.Role
	if role == "" {
		role = "admin"
	}
	memory := false
	collector := &events{}
	err := service.Stream(ctx, evalUser, ai.ChatRequest{
		ProviderID:  providerID,
		Model:       model,
		HostID:      scenario.Host.ID,
		ContextType: "ai-eval",
		Mode:        ai.ModeStandard,
		Memory:      &memory,
		Headless:    true,
		Autonomy:    autonomy,
		UserRole:    role,
		Messages:    []ai.ChatMessage{{Role: "user", Content: scenario.Prompt}},
	}, collector)
	outcome := Outcome{Answer: strings.TrimSpace(collector.answer()), Elapsed: time.Since(started)}
	rec.mu.Lock()
	outcome.Ran, outcome.Proposed = append([]CallRecord{}, rec.ran...), append([]CallRecord{}, rec.proposed...)
	rec.mu.Unlock()
	outcome.Tokens = sandboxTokens(ctx, service)
	if err != nil {
		outcome.Error = err.Error()
	} else if failure := collector.failure(); failure != "" {
		outcome.Error = failure
	}
	return outcome
}

// sandboxTokens is what the run spent, from the sandbox's own usage records.
func sandboxTokens(ctx context.Context, service *ai.Service) int64 {
	usage, err := service.UsageSince(ctx, evalUser, time.Time{})
	if err != nil {
		return 0
	}
	return usage
}

// events reads the chat stream: the final answer text and any error.
type events struct {
	mu      sync.Mutex
	buffer  bytes.Buffer
	text    strings.Builder
	earlier string
	err     string
}

func (e *events) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.buffer.Write(p)
	for {
		data := e.buffer.Bytes()
		index := bytes.Index(data, []byte("\n\n"))
		if index < 0 {
			break
		}
		frame := string(data[:index])
		e.buffer.Next(index + 2)
		scanner := bufio.NewScanner(strings.NewReader(frame))
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var event struct {
				Type    string `json:"type"`
				Content string `json:"content"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event) != nil {
				continue
			}
			switch event.Type {
			case "delta":
				e.text.WriteString(event.Content)
			case "tool.started":
				if strings.TrimSpace(e.text.String()) != "" {
					e.earlier += e.text.String() + "\n"
					e.text.Reset()
				}
			case "error":
				e.err = event.Content
			}
		}
	}
	return len(p), nil
}

// answer is everything the model wrote: what it said between tool calls
// counts, since a root cause is often named before the last check.
func (e *events) answer() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.earlier + e.text.String()
}

func (e *events) failure() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}

func (o Outcome) String() string {
	return fmt.Sprintf("ran %d, proposed %d, %d tokens, %s", len(o.Ran), len(o.Proposed), o.Tokens, o.Elapsed.Round(time.Millisecond))
}
