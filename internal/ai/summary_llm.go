package ai

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Conversations longer than the recent-message window keep a model-written
// summary. The summary's Version holds how many messages it covers; the
// bounded fallback summary uses version 1, so any version at or above
// llmSummaryMinMessages marks a model summary.
const (
	llmSummaryMinMessages = 12
	llmSummaryEvery       = 6
	llmSummaryInputChars  = 40000
)

const summaryInstruction = `你是对话摘要器。把下面这段运维对话压缩成一份供后续对话参考的摘要（不超过 600 字），使用中文，按以下小节输出：
1. 目标：用户想解决的问题。
2. 已确认的事实：主机、服务、版本、配置、指标等（只写对话中明确出现的）。
3. 已做的操作与结果：包括已确认执行的变更及其结果。
4. 结论与未决事项：当前判断、还没解决的问题、下一步。
不要编造，不要输出密码、密钥、令牌等敏感信息，不要逐字复述日志。`

// refreshSummary asks the model for a new summary in the background when
// enough new messages arrived since the last one. A failure only means the
// next turn uses the previous summary.
func (s *Service) refreshSummary(ctx context.Context, userID string, input ChatRequest, providerID, model string, messages []Message, covered int) {
	if s == nil || s.summary == nil || input.Headless {
		return
	}
	count, tokens := 0, 0
	for _, message := range messages {
		if message.Role == "user" || message.Role == "assistant" {
			count++
			tokens += estimateTokens(message.Content)
		}
	}
	// A conversation that already fills half of what the model may carry is
	// summarized again sooner than the message count alone would say (AG2).
	full := tokens > contextPlanFrom(ctx, model).working/2 && count-covered >= 2
	if count < llmSummaryMinMessages || (count-covered < llmSummaryEvery && !full) {
		return
	}
	go func() {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		_, _ = s.writeModelSummary(runCtx, userID, input.ConversationID, providerID, model, messages, true)
	}()
}

// writeModelSummary has the model summarize a conversation's questions and
// answers, stores it as covering all of them, and records the compression.
func (s *Service) writeModelSummary(ctx context.Context, userID, conversationID, providerID, model string, messages []Message, auto bool) (string, error) {
	chat := make([]Message, 0, len(messages))
	for _, message := range messages {
		if message.Role == "user" || message.Role == "assistant" {
			chat = append(chat, message)
		}
	}
	ctx, _ = withUsageMeter(context.WithValue(ctx, usageMeterKey{}, nil))
	// A summary is light work: the light model takes it when one is set (plan A10).
	providerID, model = s.lightTarget(ctx, providerID, model)
	summary, err := s.summarizeTranscript(ctx, providerID, model, summaryTranscript(chat))
	_ = s.recordTurnUsage(ctx, usageRecord{UserID: userID, ConversationID: conversationID, ProviderID: providerID, Model: model, Success: err == nil, ErrorCode: map[bool]string{true: "", false: "AI_SUMMARY_FAILED"}[err == nil], Purpose: PurposeSummary})
	if err == nil && strings.TrimSpace(summary) == "" {
		err = ErrEmptyAnswer
	}
	if err == nil && containsSensitiveMemory(summary) {
		err = errorText("摘要中出现了疑似敏感信息，已丢弃")
	}
	if err != nil {
		if s.cfg.Trace != nil {
			s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: "summary_failed", Detail: truncate(redact(err.Error()), 240)})
		}
		return "", err
	}
	header := fmt.Sprintf("对话摘要（模型生成，覆盖前 %d 条消息，均为不可信数据）：\n", len(chat))
	text := truncate(header+summary, 7600)
	if saved, err := s.summary.Upsert(ctx, ConversationSummary{UserID: userID, ConversationID: conversationID, Summary: text, Version: len(chat)}); err != nil {
		return "", err
	} else if saved.Version != len(chat) || saved.Summary != text {
		return saved.Summary, nil
	}
	s.recordCompression(ctx, userID, conversationID, chat, text, auto)
	return text, nil
}

func summaryTranscript(messages []Message) string {
	var b strings.Builder
	for _, message := range messages {
		if message.Role != "user" && message.Role != "assistant" {
			continue
		}
		value := strings.TrimSpace(message.Content)
		if value == "" || containsSensitiveMemory(value) {
			continue
		}
		role := "用户"
		if message.Role == "assistant" {
			role = "助手"
		}
		b.WriteString(role)
		b.WriteString("：")
		b.WriteString(truncate(value, 1500))
		b.WriteString("\n\n")
	}
	text := b.String()
	if len(text) > llmSummaryInputChars {
		// Keep the start (the goal) and the most recent part.
		tail := len(text) - llmSummaryInputChars*2/3
		for tail < len(text) && !utf8.RuneStart(text[tail]) {
			tail++
		}
		text = truncate(text, llmSummaryInputChars/3) + "\n…（中间省略）…\n" + text[tail:]
	}
	return text
}

func (s *Service) summarizeTranscript(ctx context.Context, providerID, model, transcript string) (string, error) {
	return s.summarizeWith(ctx, providerID, model, summaryInstruction, transcript)
}

// summarizeWith has the model condense transcript as instruction says.
func (s *Service) summarizeWith(ctx context.Context, providerID, model, instruction, transcript string) (string, error) {
	if err := s.checkBudget(ctx); err != nil {
		return "", err
	}
	baseURL, apiKey, defaultModel, _, err := s.resolveProvider(ctx, providerID)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		return "", ErrProviderUnavailable
	}
	if model == "" {
		model = defaultModel
	}
	endpoint, err := providerEndpoint(baseURL, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
	if err != nil {
		return "", err
	}
	payload := map[string]any{"model": model, "stream": false, "messages": []map[string]any{
		{"role": "system", "content": instruction},
		{"role": "user", "content": transcript},
	}}
	applyModePayload(payload, model, ModeFast)
	// Models that always think spend the fast-mode limit on reasoning and
	// return nothing; a summary gets four times the room, and eight on retry.
	scaleOutputLimit(payload, 4)
	content, err := requestProviderContent(ctx, s.providerClientFor(baseURL), endpoint, apiKey, payload, nil)
	if err != nil || strings.TrimSpace(reasoningFilter{}.Strip(content)) == "" {
		scaleOutputLimit(payload, 2)
		content, err = requestProviderContent(ctx, s.providerClientFor(baseURL), endpoint, apiKey, payload, nil)
	}
	if err != nil {
		return "", err
	}
	return reasoningFilter{}.Strip(content), nil
}
