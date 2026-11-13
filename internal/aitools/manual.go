package aitools

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/docs/manual"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// manual_search (plan A9): the user manual ships inside the panel; the
// assistant searches it for "how do I…" questions and cites the section with
// a "manual:" link, which the browser shows as a button that opens the help
// drawer at that section.

const manualExcerptRunes = 1500

func (d *Deps) manualTool() ai.LocalTool {
	return ai.LocalTool{
		Name: "manual_search", ReadOnly: true,
		Description: "检索面板用户手册（中文）。用户问面板怎么用、某个功能在哪、怎么设置时先查手册，按手册回答，并把返回的 cite 原样写进回答作为来源（用户看到的是打开手册该节的按钮）。用中文关键词检索，如「网站 伪静态」「备份 异地」。",
		Parameters: object(map[string]any{
			"query": str("中文关键词，例如：网站 伪静态、终端 广播输入、告警 阈值"),
		}, "query"),
		Run: d.manualSearch,
	}
}

func (d *Deps) manualSearch(_ context.Context, call ai.LocalCall) (any, error) {
	query := strings.TrimSpace(arg(call.Arguments, "query"))
	if query == "" || utf8.RuneCountInString(query) > 200 {
		return nil, errors.New("请给出 1–200 字的检索词")
	}
	hits := manual.Search(query, 3)
	sections := make([]map[string]any, 0, len(hits))
	for _, hit := range hits {
		body := hit.Body
		if utf8.RuneCountInString(body) > manualExcerptRunes {
			body = string([]rune(body)[:manualExcerptRunes]) + "…"
		}
		sections = append(sections, map[string]any{
			"title":   hit.Title,
			"chapter": hit.Chapter,
			"anchor":  hit.Anchor,
			"text":    body,
			"cite":    "[手册：" + hit.Title + "](manual:" + hit.Chapter + "#" + hit.Anchor + ")",
		})
	}
	result := map[string]any{"sections": sections}
	if len(sections) == 0 {
		result["note"] = "手册里没有找到相关内容；换个关键词，或说明手册没有写到"
	}
	return result, nil
}
