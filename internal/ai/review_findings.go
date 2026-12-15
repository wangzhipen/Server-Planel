package ai

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// review_findings (DA10): the end of a code review. The assistant hands in
// what the review found, each with a severity, place and suggested fix; the
// page shows them most severe first with a "fix this one" button. It changes
// nothing.

const (
	reviewToolName    = "review_findings"
	reviewMaxFindings = 40
)

// ReviewFinding is one problem a review found.
type ReviewFinding struct {
	Severity string `json:"severity"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Fix      string `json:"fix,omitempty"`
}

var reviewSeverityRank = map[string]int{"high": 0, "medium": 1, "low": 2}

// parseReviewFindings reads and orders the findings of a call.
func parseReviewFindings(arguments map[string]any) ([]ReviewFinding, error) {
	raw, _ := arguments["findings"].([]any)
	if len(raw) > reviewMaxFindings {
		return nil, errors.New("一次最多 40 条发现，把最重要的列出来")
	}
	out := make([]ReviewFinding, 0, len(raw))
	for _, item := range raw {
		object, _ := item.(map[string]any)
		finding := ReviewFinding{
			Severity: strings.ToLower(strings.TrimSpace(stringArgument(object, "severity"))),
			File:     clipRunes(strings.TrimSpace(stringArgument(object, "file")), 300),
			Title:    clipRunes(strings.TrimSpace(stringArgument(object, "title")), 200),
			Detail:   clipRunes(strings.TrimSpace(stringArgument(object, "detail")), 2000),
			Fix:      clipRunes(strings.TrimSpace(stringArgument(object, "fix")), 2000),
		}
		if line, ok := object["line"].(float64); ok && line > 0 && line < 10_000_000 {
			finding.Line = int(line)
		}
		if _, ok := reviewSeverityRank[finding.Severity]; !ok {
			return nil, errors.New("severity 只能是 high、medium 或 low")
		}
		if finding.Title == "" {
			return nil, errors.New("每条发现都要有 title")
		}
		out = append(out, finding)
	}
	sort.SliceStable(out, func(a, b int) bool { return reviewSeverityRank[out[a].Severity] < reviewSeverityRank[out[b].Severity] })
	return out, nil
}

func (s *Service) reviewTool() LocalTool {
	finding := map[string]any{"type": "object", "properties": map[string]any{
		"severity": map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}, "description": "high：会出错、丢数据或有安全问题；medium：应该修；low：建议"},
		"file":     map[string]any{"type": "string", "description": "相对工作区根的文件"},
		"line":     map[string]any{"type": "integer", "description": "行号"},
		"title":    map[string]any{"type": "string", "description": "一句话说明问题"},
		"detail":   map[string]any{"type": "string", "description": "为什么是问题，什么情况下出错"},
		"fix":      map[string]any{"type": "string", "description": "具体怎么改"},
	}, "required": []string{"severity", "title"}}
	return LocalTool{
		Name:        reviewToolName,
		ReadOnly:    true,
		Description: "代码审查的结论：审查完（/review、审查分支或 PR 时）调用一次，列出发现的问题，每条带严重程度、位置和修改建议。页面会按严重程度列出，用户可以逐条点「修这一条」。没有发现问题时 findings 传空数组并在 summary 里说明。只记录结论，不改任何东西。",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"scope":    map[string]any{"type": "string", "description": "审查了什么：未提交的改动、分支 x 相对 main、PR #12 等"},
			"summary":  map[string]any{"type": "string", "description": "总体结论，一两句话"},
			"findings": map[string]any{"type": "array", "items": finding, "description": "发现的问题"},
		}, "required": []string{"scope", "findings"}},
		Run: func(_ context.Context, call LocalCall) (any, error) {
			findings, err := parseReviewFindings(call.Arguments)
			if err != nil {
				return nil, err
			}
			counts := map[string]int{"high": 0, "medium": 0, "low": 0}
			for _, item := range findings {
				counts[item.Severity]++
			}
			return map[string]any{
				"scope":    clipRunes(strings.TrimSpace(stringArgument(call.Arguments, "scope")), 200),
				"summary":  clipRunes(strings.TrimSpace(stringArgument(call.Arguments, "summary")), 1000),
				"findings": findings,
				"counts":   counts,
				"note":     "结论已经展示给用户。不要自己开始修；等用户点「修这一条」或明确要求再改。",
			}, nil
		},
	}
}
