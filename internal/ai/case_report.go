package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// A case is a long task written up after it ends: what the problem was and
// why it mattered (background), what was set out to do (initiation), each
// step with its result, the problems met along the way and how they were
// handled, what was solved, the conclusion and what remains. The model drafts
// it from the conversation and its tool records as structured JSON; the panel
// renders the report and a knowledge entry from that, so a missing section
// shows up as missing rather than as invented prose.

type CaseStep struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Result string `json:"result"`
}

type CaseProblem struct {
	Problem  string `json:"problem"`
	Handling string `json:"handling"`
}

type CaseDocument struct {
	Title      string        `json:"title"`
	Summary    string        `json:"summary"`
	Background string        `json:"background"`
	Initiation string        `json:"initiation"`
	Steps      []CaseStep    `json:"steps"`
	Problems   []CaseProblem `json:"problems"`
	Resolved   []string      `json:"resolved"`
	Unresolved []string      `json:"unresolved"`
	Conclusion string        `json:"conclusion"`
	Verify     string        `json:"verification"`
	FollowUps  []string      `json:"followUps"`
	Knowledge  struct {
		Problem  string `json:"problem"`
		Cause    string `json:"cause"`
		Solution string `json:"solution"`
	} `json:"knowledge"`
}

// CaseResult is a drafted case, rendered for the report and the knowledge base.
type CaseResult struct {
	Document CaseDocument
	Report   Report
	// The knowledge entry's three fields.
	Problem, Analysis, Solution string
}

// ErrCaseTooShort means the conversation has too little to write up.
var ErrCaseTooShort = errorText("对话内容太少，还不能整理成报告")

const caseInstruction = `你是运维故障复盘助手。根据下面这段运维对话（含工具调用记录），整理一份完整的处理报告。
只输出一个 JSON 对象，不要输出任何其他文字或代码块标记。字段：
{
  "title": "简短标题，如：web01 数据库连接失败排查与修复",
  "summary": "一两句话的总体结论",
  "background": "背景：发生了什么、影响了什么、在哪些主机/服务上、何时发现",
  "initiation": "立项：这次处理的目标、范围和判断成功的标准",
  "steps": [{"title": "步骤名称", "detail": "做了什么（含关键命令或检查项）", "result": "得到了什么结果/发现"}],
  "problems": [{"problem": "处理过程中遇到的问题或阻碍", "handling": "如何应对的"}],
  "resolved": ["已经解决的问题，每条一句"],
  "unresolved": ["尚未解决或需要人工跟进的问题"],
  "conclusion": "最终结论：根本原因、做了哪些变更、当前状态",
  "verification": "如何验证已解决（命令、指标或现象）",
  "followUps": ["后续建议"],
  "knowledge": {"problem": "故障现象（用于以后检索）", "cause": "根本原因分析", "solution": "解决办法与验证方式，按步骤写"}
}
要求：
- 只写对话和工具记录中真实出现的内容，没有的信息写空字符串或空数组，不要编造。
- steps 按时间顺序，覆盖每个关键排查与操作步骤（通常 4 到 15 步）。
- 不要输出密码、密钥、令牌等敏感信息。`

// allMessages is every row of a conversation, tool records included.
func allMessages(ctx context.Context, s *Service, userID, conversationID string) ([]Message, error) {
	var out []Message
	for offset := 0; offset < 2000; offset += 200 {
		page, err := listMessages(ctx, s.db, userID, conversationID, 200, offset)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < 200 {
			break
		}
	}
	return out, nil
}

// caseTranscript lays the conversation out for the model: questions and
// answers in full (bounded), each tool call as one line.
func caseTranscript(messages []Message) (string, []string) {
	var b strings.Builder
	toolSet := map[string]bool{}
	for _, message := range messages {
		at := message.CreatedAt.Local().Format("01-02 15:04")
		switch message.Role {
		case "user":
			fmt.Fprintf(&b, "[%s 用户] %s\n\n", at, truncate(message.Content, 2500))
		case "assistant":
			fmt.Fprintf(&b, "[%s 助手] %s\n\n", at, truncate(message.Content, 3000))
		case "tool":
			var row struct {
				ToolName string         `json:"toolName"`
				Host     string         `json:"host"`
				Status   string         `json:"status"`
				Result   map[string]any `json:"result"`
			}
			if json.Unmarshal([]byte(message.Content), &row) != nil || row.ToolName == "" {
				continue
			}
			toolSet[row.ToolName] = true
			detail := ""
			for _, key := range []string{"summary", "command", "detail", "error", "output", "stdout"} {
				if value, ok := row.Result[key].(string); ok && strings.TrimSpace(value) != "" {
					detail = key + "=" + strings.Join(strings.Fields(value), " ")
					break
				}
			}
			fmt.Fprintf(&b, "[%s 工具 %s %s %s] %s\n", at, row.ToolName, row.Host, row.Status, truncate(detail, 400))
		}
	}
	text := b.String()
	const limit = 60000
	if len(text) > limit {
		head := truncate(text, limit/3)
		tail := len(text) - limit*2/3
		for tail < len(text) && (text[tail]&0xC0) == 0x80 {
			tail++
		}
		text = head + "\n…（中间省略）…\n" + text[tail:]
	}
	tools := make([]string, 0, len(toolSet))
	for name := range toolSet {
		tools = append(tools, name)
	}
	sort.Strings(tools)
	return text, tools
}

func parseCaseDocument(content string) (CaseDocument, error) {
	content = reasoningFilter{}.Strip(content)
	start, end := strings.Index(content, "{"), strings.LastIndex(content, "}")
	if start < 0 || end <= start {
		return CaseDocument{}, errors.New("AI did not return a case document")
	}
	var document CaseDocument
	if err := json.Unmarshal([]byte(content[start:end+1]), &document); err != nil {
		return CaseDocument{}, errors.New("AI returned a malformed case document")
	}
	if strings.TrimSpace(document.Title) == "" && strings.TrimSpace(document.Conclusion) == "" && len(document.Steps) == 0 {
		return CaseDocument{}, errors.New("AI returned an empty case document")
	}
	return document, nil
}

// BuildCase drafts a case from one of the user's conversations.
func (s *Service) BuildCase(ctx context.Context, userID, conversationID, providerID, model string) (CaseResult, error) {
	if err := s.ready(); err != nil {
		return CaseResult{}, err
	}
	conversation, err := getConversation(ctx, s.db, userID, conversationID)
	if err != nil {
		return CaseResult{}, ErrNotFound
	}
	messages, err := allMessages(ctx, s, userID, conversationID)
	if err != nil {
		return CaseResult{}, err
	}
	chat := 0
	for _, message := range messages {
		if message.Role == "user" || message.Role == "assistant" {
			chat++
		}
	}
	if chat < 2 {
		return CaseResult{}, ErrCaseTooShort
	}
	if providerID == "" {
		for i := len(messages) - 1; i >= 0; i-- {
			if messages[i].Role == "assistant" && messages[i].ProviderID != "" {
				providerID, model = messages[i].ProviderID, messages[i].Model
				break
			}
		}
	}
	transcript, tools := caseTranscript(messages)
	baseURL, apiKey, defaultModel, _, err := s.resolveProvider(ctx, providerID)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		return CaseResult{}, ErrProviderUnavailable
	}
	if model == "" {
		model = defaultModel
	}
	endpoint, err := providerEndpoint(baseURL, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
	if err != nil {
		return CaseResult{}, err
	}
	started := s.cfg.Now()
	ctx, meter := withUsageMeter(context.WithValue(ctx, usageMeterKey{}, nil))
	var document CaseDocument
	for attempt := 0; attempt < 2; attempt++ {
		prompt := transcript
		if attempt > 0 {
			prompt += "\n\n（上一次输出不是合法 JSON。这次只输出 JSON 对象本身。）"
		}
		payload := map[string]any{"model": model, "stream": false, "messages": []map[string]any{{"role": "system", "content": caseInstruction}, {"role": "user", "content": "对话标题：" + conversation.Title + "\n\n" + prompt}}}
		applyModePayload(payload, model, ModeStandard)
		// A full write-up after the model's reasoning needs room.
		scaleOutputLimit(payload, 4)
		var content string
		content, err = requestProviderContent(ctx, s.providerClientFor(baseURL), endpoint, apiKey, payload, nil)
		if err == nil {
			document, err = parseCaseDocument(content)
		}
		if err == nil {
			break
		}
	}
	_, _, total, _ := meter.Totals()
	_ = s.recordTurnUsage(ctx, usageRecord{UserID: userID, ConversationID: conversationID, ProviderID: providerID, Model: model, Success: err == nil, ErrorCode: map[bool]string{true: "", false: "AI_CASE_FAILED"}[err == nil], Purpose: PurposeCase})
	if err != nil {
		return CaseResult{}, err
	}
	result := CaseResult{Document: document}
	content := renderCase(document, conversation, tools, s.cfg.Now())
	result.Report = Report{Kind: "case", Title: firstNonEmpty(document.Title, conversation.Title, "处理报告"), HostID: conversation.DefaultHostID, Source: "conversation:" + conversationID, Status: "success", Summary: truncate(document.Summary, 600), Content: content, Tools: tools, Tokens: total, ElapsedMS: s.cfg.Now().Sub(started).Milliseconds()}
	result.Problem, result.Analysis, result.Solution = caseKnowledge(document)
	return result, nil
}

func list(b *strings.Builder, items []string) {
	written := false
	for _, item := range items {
		if strings.TrimSpace(item) != "" {
			fmt.Fprintf(b, "- %s\n", strings.TrimSpace(item))
			written = true
		}
	}
	if !written {
		b.WriteString("（无）\n")
	}
}

func section(b *strings.Builder, title, body string) {
	fmt.Fprintf(b, "\n## %s\n\n", title)
	if strings.TrimSpace(body) == "" {
		body = "（对话中没有相关信息）"
	}
	b.WriteString(strings.TrimSpace(body) + "\n")
}

func renderCase(document CaseDocument, conversation Conversation, tools []string, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", firstNonEmpty(document.Title, conversation.Title, "处理报告"))
	fmt.Fprintf(&b, "> 整理时间：%s · 来源对话：%s", now.Local().Format("2006-01-02 15:04"), conversation.Title)
	if len(tools) > 0 {
		fmt.Fprintf(&b, " · 使用工具 %d 种", len(tools))
	}
	b.WriteString("\n")
	if strings.TrimSpace(document.Summary) != "" {
		fmt.Fprintf(&b, "\n**结论摘要：**%s\n", strings.TrimSpace(document.Summary))
	}
	section(&b, "一、背景", document.Background)
	section(&b, "二、立项（目标与范围）", document.Initiation)
	b.WriteString("\n## 三、处理步骤\n\n")
	if len(document.Steps) == 0 {
		b.WriteString("（对话中没有相关信息）\n")
	}
	for i, step := range document.Steps {
		fmt.Fprintf(&b, "%d. **%s**", i+1, firstNonEmpty(step.Title, fmt.Sprintf("步骤 %d", i+1)))
		if detail := strings.TrimSpace(step.Detail); detail != "" {
			fmt.Fprintf(&b, "\n   - 操作：%s", detail)
		}
		if result := strings.TrimSpace(step.Result); result != "" {
			fmt.Fprintf(&b, "\n   - 结果：%s", result)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## 四、处理过程中遇到的问题\n\n")
	if len(document.Problems) == 0 {
		b.WriteString("（无）\n")
	} else {
		b.WriteString("| 问题 | 应对 |\n| --- | --- |\n")
		for _, problem := range document.Problems {
			fmt.Fprintf(&b, "| %s | %s |\n", tableCell(problem.Problem), tableCell(problem.Handling))
		}
	}
	b.WriteString("\n## 五、已解决的问题\n\n")
	list(&b, document.Resolved)
	if len(document.Unresolved) > 0 {
		b.WriteString("\n**仍需跟进：**\n\n")
		list(&b, document.Unresolved)
	}
	section(&b, "六、最终结论", document.Conclusion)
	section(&b, "七、验证方式", document.Verify)
	b.WriteString("\n## 八、后续建议\n\n")
	list(&b, document.FollowUps)
	if len(tools) > 0 {
		fmt.Fprintf(&b, "\n---\n使用的工具：%s\n", strings.Join(tools, "、"))
	}
	return maskSensitiveLines(b.String())
}

func tableCell(value string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(value), " "), "|", "\\|")
}

// maskSensitiveLines hides any line that looks like it carries a secret.
func maskSensitiveLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if containsSensitiveMemory(line) {
			lines[i] = "（此行含疑似敏感信息，已隐去）"
		}
	}
	return strings.Join(lines, "\n")
}

// caseKnowledge is the knowledge entry: the symptom to search by, the
// background and cause, and the fix step by step with its verification.
func caseKnowledge(document CaseDocument) (string, string, string) {
	problem := firstNonEmpty(document.Knowledge.Problem, document.Title, document.Summary)
	var analysis strings.Builder
	if value := strings.TrimSpace(document.Background); value != "" {
		fmt.Fprintf(&analysis, "背景：%s\n", value)
	}
	if value := strings.TrimSpace(document.Initiation); value != "" {
		fmt.Fprintf(&analysis, "目标：%s\n", value)
	}
	if value := strings.TrimSpace(document.Knowledge.Cause); value != "" {
		fmt.Fprintf(&analysis, "根本原因：%s\n", value)
	}
	if len(document.Problems) > 0 {
		analysis.WriteString("处理中遇到的问题：\n")
		for _, item := range document.Problems {
			fmt.Fprintf(&analysis, "- %s → %s\n", strings.TrimSpace(item.Problem), strings.TrimSpace(item.Handling))
		}
	}
	var solution strings.Builder
	if value := strings.TrimSpace(document.Knowledge.Solution); value != "" {
		fmt.Fprintf(&solution, "%s\n", value)
	}
	if len(document.Steps) > 0 {
		solution.WriteString("\n处理步骤：\n")
		for i, step := range document.Steps {
			fmt.Fprintf(&solution, "%d. %s：%s", i+1, strings.TrimSpace(step.Title), strings.TrimSpace(step.Detail))
			if result := strings.TrimSpace(step.Result); result != "" {
				fmt.Fprintf(&solution, "（结果：%s）", result)
			}
			solution.WriteString("\n")
		}
	}
	if len(document.Resolved) > 0 {
		fmt.Fprintf(&solution, "\n已解决：%s\n", strings.Join(document.Resolved, "；"))
	}
	if value := strings.TrimSpace(document.Conclusion); value != "" {
		fmt.Fprintf(&solution, "结论：%s\n", value)
	}
	if value := strings.TrimSpace(document.Verify); value != "" {
		fmt.Fprintf(&solution, "验证：%s\n", value)
	}
	return truncate(maskSensitiveLines(problem), 1900), truncate(maskSensitiveLines(analysis.String()), 11000), truncate(maskSensitiveLines(solution.String()), 11000)
}
