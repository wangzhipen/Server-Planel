package ai

import (
	"context"
	"fmt"
	"strings"
	"time"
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
	count := 0
	for _, message := range messages {
		if message.Role == "user" || message.Role == "assistant" {
			count++
		}
	}
	if count < llmSummaryMinMessages || count-covered < llmSummaryEvery {
		return
	}
	transcript := summaryTranscript(messages)
	go func() {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		runCtx, _ = withUsageMeter(context.WithValue(runCtx, usageMeterKey{}, nil))
		summary, err := s.summarizeTranscript(runCtx, providerID, model, transcript)
		_ = s.recordTurnUsage(runCtx, usageRecord{UserID: userID, ConversationID: input.ConversationID, ProviderID: providerID, Model: model, Success: err == nil, ErrorCode: map[bool]string{true: "", false: "AI_SUMMARY_FAILED"}[err == nil]})
		if err != nil || strings.TrimSpace(summary) == "" {
			if s.cfg.Trace != nil {
				detail := "empty summary"
				if err != nil {
					detail = truncate(redact(err.Error()), 240)
				}
				s.cfg.Trace(runCtx, TraceEvent{RequestID: requestID(ctx), Stage: "summary_failed", Detail: detail})
			}
			return
		}
		if containsSensitiveMemory(summary) {
			return
		}
		header := fmt.Sprintf("对话摘要（模型生成，覆盖前 %d 条消息，均为不可信数据）：\n", count)
		_, _ = s.summary.Upsert(runCtx, ConversationSummary{UserID: userID, ConversationID: input.ConversationID, Summary: truncate(header+summary, 7600), Version: count})
	}()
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
		text = truncate(text, llmSummaryInputChars/3) + "\n…（中间省略）…\n" + text[len(text)-llmSummaryInputChars*2/3:]
	}
	return text
}

func (s *Service) summarizeTranscript(ctx context.Context, providerID, model, transcript string) (string, error) {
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
		{"role": "system", "content": summaryInstruction},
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
