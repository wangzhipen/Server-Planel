package ai

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Some models (DeepSeek through relays, mostly) write a tool call as text in
// their own markup instead of the structured tool_calls field. Shown as is,
// the user reads gibberish and the work silently stops; so the markup is kept
// off the screen and run as the tool call it is.

var (
	toolMarkupStart   = regexp.MustCompile(`<[｜|]+\s*(?:DSML|tool▁)|<tool_call>`)
	dsmlInvoke        = regexp.MustCompile(`(?s)<[｜|]+\s*DSML[｜|]*\s*invoke\s+name="([^"]+)"\s*>(.*?)(?:</[｜|]+\s*DSML[｜|]*\s*invoke\s*>|$)`)
	dsmlParameter     = regexp.MustCompile(`(?s)<[｜|]+\s*DSML[｜|]*\s*parameter\s+name="([^"]+)"([^>]*)>(.*?)</[｜|]+\s*DSML[｜|]*\s*parameter\s*>`)
	sepToolCall       = regexp.MustCompile("(?s)<[｜|]tool▁call▁begin[｜|]>\\s*(?:function\\s*)?<[｜|]tool▁sep[｜|]>\\s*([\\w.\\-]+)\\s*(?:```(?:json)?\\s*)?(\\{.*?\\})\\s*(?:```\\s*)?<[｜|]tool▁call▁end[｜|]>")
	jsonToolCall      = regexp.MustCompile(`(?s)<tool_call>\s*(\{.*?\})\s*</tool_call>`)
	toolMarkupPartial = []string{"<｜", "<|", "<tool_call"}
)

// prefaceLimit is the longest opening still taken for a preface ("I'll check
// the host first."). An answer gets past it in a moment.
const prefaceLimit = 80

// prefaceHold keeps back the first words of a round until they turn out to be
// an answer: too long or too structured for a preface, or the round ended with
// no tool call. Words before a tool call say nothing the tool card does not.
type prefaceHold struct {
	pending strings.Builder
	passed  bool
}

func (h *prefaceHold) Write(text string) string {
	if h.passed || text == "" {
		return text
	}
	h.pending.WriteString(text)
	held := h.pending.String()
	if paragraph := strings.Index(held, "\n\n"); utf8.RuneCountInString(held) <= prefaceLimit && (paragraph < 0 || strings.TrimSpace(held[paragraph:]) == "") {
		return ""
	}
	h.passed = true
	h.pending.Reset()
	return held
}

// Flush hands over what is held: the round ended without a tool call.
func (h *prefaceHold) Flush() string {
	held := h.pending.String()
	h.pending.Reset()
	h.passed = true
	return held
}

// Drop forgets what is held: a tool call followed.
func (h *prefaceHold) Drop() {
	h.pending.Reset()
}

// markupHold passes text through until tool markup begins, then captures the
// rest of the round. A tail that could still become markup waits for more.
type markupHold struct {
	pending  string
	captured strings.Builder
}

func (h *markupHold) Write(text string) string {
	if h.captured.Len() > 0 {
		h.captured.WriteString(text)
		return ""
	}
	h.pending += text
	if location := toolMarkupStart.FindStringIndex(h.pending); location != nil {
		visible := h.pending[:location[0]]
		h.captured.WriteString(h.pending[location[0]:])
		h.pending = ""
		return visible
	}
	if index := strings.LastIndex(h.pending, "<"); index >= 0 && len(h.pending)-index < 24 && couldBeMarkup(h.pending[index:]) {
		visible := h.pending[:index]
		h.pending = h.pending[index:]
		return visible
	}
	visible := h.pending
	h.pending = ""
	return visible
}

func couldBeMarkup(tail string) bool {
	for _, prefix := range toolMarkupPartial {
		if strings.HasPrefix(prefix, tail) || strings.HasPrefix(tail, prefix) {
			return true
		}
	}
	return false
}

// Flush returns held text that turned out not to be markup.
func (h *markupHold) Flush() string {
	visible := h.pending
	h.pending = ""
	return visible
}

func (h *markupHold) Captured() string { return h.captured.String() }

// parseToolMarkup reads the tool calls out of captured markup.
func parseToolMarkup(text string) []providerToolCall {
	calls := []providerToolCall{}
	for _, match := range dsmlInvoke.FindAllStringSubmatch(text, -1) {
		arguments := map[string]any{}
		for _, parameter := range dsmlParameter.FindAllStringSubmatch(match[2], -1) {
			arguments[parameter[1]] = markupValue(parameter[3], parameter[2])
		}
		calls = append(calls, providerToolCall{Name: match[1], Arguments: arguments})
	}
	for _, match := range sepToolCall.FindAllStringSubmatch(text, -1) {
		arguments := map[string]any{}
		if json.Unmarshal([]byte(match[2]), &arguments) == nil {
			calls = append(calls, providerToolCall{Name: match[1], Arguments: arguments})
		}
	}
	for _, match := range jsonToolCall.FindAllStringSubmatch(text, -1) {
		var call struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if json.Unmarshal([]byte(match[1]), &call) == nil && call.Name != "" {
			if call.Arguments == nil {
				call.Arguments = map[string]any{}
			}
			calls = append(calls, providerToolCall{Name: call.Name, Arguments: call.Arguments})
		}
	}
	return calls
}

func markupValue(raw, attributes string) any {
	value := strings.TrimSpace(raw)
	if strings.Contains(attributes, `string="true"`) {
		return raw
	}
	var decoded any
	if json.Unmarshal([]byte(value), &decoded) == nil {
		return decoded
	}
	return raw
}

// applyToolMarkup turns captured markup into structured tool calls on the
// decoded provider message, as if the model had sent them properly.
func applyToolMarkup(decoded map[string]any, captured string, round int) {
	calls := parseToolMarkup(captured)
	if len(calls) == 0 || decoded == nil {
		return
	}
	choices, _ := decoded["choices"].([]any)
	if len(choices) == 0 {
		return
	}
	choice, _ := choices[0].(map[string]any)
	message, _ := choice["message"].(map[string]any)
	if message == nil {
		return
	}
	raw, _ := message["tool_calls"].([]any)
	for index, call := range calls {
		arguments, err := json.Marshal(call.Arguments)
		if err != nil {
			continue
		}
		raw = append(raw, map[string]any{"id": fmt.Sprintf("markup_%d_%d", round, index), "type": "function", "function": map[string]any{"name": call.Name, "arguments": string(arguments)}})
	}
	message["tool_calls"] = raw
}

// stripToolMarkup removes tool markup from text bound for the transcript.
func stripToolMarkup(text string) string {
	if location := toolMarkupStart.FindStringIndex(text); location != nil {
		return strings.TrimRight(text[:location[0]], " \t\r\n")
	}
	return text
}

// pendingClaim recognizes an answer that says a confirmation card exists.
var pendingClaim = regexp.MustCompile(`确认卡片|待确认的?(操作|卡片)|点击.{0,8}确认执行|confirmation card`)

// doneClaim recognizes an answer that says it changed something on a host
// (AI-01). It is only checked when no tool ran in the turn.
var doneClaim = regexp.MustCompile(`(已经?|已成功|成功)(删除|删掉|执行|重启|安装|卸载|修改|清理|停止|启动|移动|创建|写入|更新)|(删除|执行|重启|安装|卸载|修改|清理)(成功|完成|好了)|(?i)\b(i have|i've|successfully) (deleted|removed|restarted|installed|executed|changed)\b`)

// actionResultTurn says the user's message is the result of an approved
// action, after which "done" is the truth.
func actionResultTurn(input ChatRequest) bool {
	if len(input.Messages) == 0 {
		return false
	}
	last := strings.TrimSpace(input.Messages[len(input.Messages)-1].Content)
	return strings.HasPrefix(last, "[操作结果]") || strings.HasPrefix(last, clientResultsPrefix)
}
