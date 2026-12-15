package ai

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"
)

// Model comparison: one question sent to two models side by side, each
// answer with how long it took and the tokens it used, so a person can see
// which model suits them before making it the default. No tools run and
// nothing is stored except the usage records.

const compareInstruction = `你是服务器运维面板里的 AI 助手。直接回答用户的问题，用中文（用户用英文时用英文），条理清楚、简洁。这是一次模型对比，不能调用工具，也看不到面板数据。`

const compareQuestionLimit = 4000

// CompareTarget names one side of a comparison.
type CompareTarget struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model"`
}

// CompareAnswer is one model's answer.
type CompareAnswer struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model"`
	Answer     string `json:"answer,omitempty"`
	Error      string `json:"error,omitempty"`
	ElapsedMS  int64  `json:"elapsedMs"`
	Tokens     int64  `json:"tokens,omitempty"`
}

// ErrCompareInput is returned for an empty or too long question.
var ErrCompareInput = errorText("请填写要对比的问题（不超过 4000 字）")

// CompareModels asks every target the same question at once.
func (s *Service) CompareModels(ctx context.Context, userID, question string, targets []CompareTarget) ([]CompareAnswer, error) {
	question = strings.TrimSpace(question)
	if question == "" || len([]rune(question)) > compareQuestionLimit || len(targets) == 0 || len(targets) > 3 {
		return nil, ErrCompareInput
	}
	if err := s.checkBudget(ctx); err != nil {
		return nil, err
	}
	answers := make([]CompareAnswer, len(targets))
	var wait sync.WaitGroup
	for index, target := range targets {
		wait.Add(1)
		go func(index int, target CompareTarget) {
			defer wait.Done()
			answers[index] = s.compareOne(ctx, userID, question, target)
		}(index, target)
	}
	wait.Wait()
	return answers, nil
}

func (s *Service) compareOne(ctx context.Context, userID, question string, target CompareTarget) CompareAnswer {
	result := CompareAnswer{ProviderID: target.ProviderID, Model: strings.TrimSpace(target.Model)}
	ctx, meter := withUsageMeter(context.WithValue(ctx, usageMeterKey{}, nil))
	started := time.Now()
	answer, err := func() (string, error) {
		baseURL, apiKey, defaultModel, _, err := s.resolveProvider(ctx, target.ProviderID)
		if err != nil || strings.TrimSpace(apiKey) == "" {
			return "", ErrProviderUnavailable
		}
		if result.Model == "" {
			result.Model = defaultModel
		}
		endpoint, err := providerEndpoint(baseURL, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
		if err != nil {
			return "", err
		}
		payload := map[string]any{"model": result.Model, "stream": false, "messages": []map[string]any{
			{"role": "system", "content": compareInstruction},
			{"role": "user", "content": question},
		}}
		applyModePayload(payload, result.Model, ModeStandard)
		content, err := requestProviderContent(ctx, s.providerClientFor(baseURL), endpoint, apiKey, payload, nil)
		return reasoningFilter{}.Strip(content), err
	}()
	result.ElapsedMS = time.Since(started).Milliseconds()
	if err != nil {
		result.Error = err.Error()
	} else {
		result.Answer = strings.TrimSpace(answer)
	}
	if _, _, total, _ := meter.Totals(); total > 0 {
		result.Tokens = total
	}
	code := ""
	if err != nil {
		code = "AI_COMPARE_FAILED"
	}
	_ = s.recordTurnUsage(ctx, usageRecord{UserID: userID, ProviderID: target.ProviderID, Model: result.Model, Success: err == nil, ErrorCode: code, Purpose: PurposeEval, LatencyMS: sql.NullInt64{Int64: result.ElapsedMS, Valid: true}})
	return result
}
