package ai

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
)

// Native function names have a narrower grammar than MCP names. Keep a
// request-local bijection; never interpret model text as a tool invocation.
func providerFunctionName(name string) string {
	var base strings.Builder
	for _, c := range name {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			base.WriteRune(c)
		} else {
			base.WriteByte('_')
		}
	}
	value := base.String()
	if len(value) > 42 {
		value = value[:42]
	}
	digest := sha256.Sum256([]byte(name))
	return "v8_" + value + "_" + hex.EncodeToString(digest[:8])
}

var errIncompleteAnswer = errorText("模型回复不完整，已停止本轮处理，请检查已返回的内容")

// Some gateways interleave candidates or return them out of order. The
// finish reason, visible text, tool calls and the next round's history must
// always come from the same candidate. A single unnumbered choice is common.
// A nil choice with no error is a usage or an auxiliary-only stream frame.
func providerChoice(payload map[string]any) (map[string]any, error) {
	choices, ok := payload["choices"].([]any)
	if !ok && payload["choices"] != nil {
		return nil, errIncompleteAnswer
	}
	var primary map[string]any
	for _, raw := range choices {
		choice, ok := raw.(map[string]any)
		if !ok || choice == nil {
			return nil, errIncompleteAnswer
		}
		if index, indexed := choice["index"]; indexed {
			n, numeric := index.(float64)
			if !numeric || n < 0 || float64(int(n)) != n {
				return nil, errIncompleteAnswer
			}
			if n != 0 {
				continue
			}
		} else if len(choices) != 1 {
			return nil, errIncompleteAnswer
		}
		if primary != nil {
			return nil, errIncompleteAnswer
		}
		primary = choice
	}
	return primary, nil
}

func checkProviderFinish(payload map[string]any) error {
	if payload["error"] != nil {
		return classifyStreamError(payload["error"])
	}
	choice, err := providerChoice(payload)
	choices, _ := payload["choices"].([]any)
	if err != nil || choice == nil && len(choices) > 0 {
		return errIncompleteAnswer
	}
	switch choice["finish_reason"] {
	case "length", "max_tokens":
		if len(rawProviderToolCalls(payload)) > 0 {
			return ErrToolCallCutOff
		}
		return errIncompleteAnswer
	case "content_filter", "refusal":
		return errIncompleteAnswer
	}
	return nil
}

func validatedProviderToolCalls(payload map[string]any) (string, []providerToolCall, error) {
	if err := checkProviderFinish(payload); err != nil {
		return "", nil, err
	}
	for _, raw := range rawProviderToolCalls(payload) {
		call, ok := raw.(map[string]any)
		if !ok || textValue(call["id"]) == "" || call["type"] != "function" {
			return "", nil, errors.New("AI provider tool call is invalid")
		}
		fn, ok := call["function"].(map[string]any)
		if !ok || textValue(fn["name"]) == "" {
			return "", nil, errors.New("AI provider tool function is invalid")
		}
		switch arguments := fn["arguments"].(type) {
		case string:
			var object map[string]any
			if json.Unmarshal([]byte(arguments), &object) != nil || object == nil {
				return "", nil, errors.New("AI provider tool arguments are invalid")
			}
		case map[string]any:
			if arguments == nil {
				return "", nil, errors.New("AI provider tool arguments are invalid")
			}
		default:
			return "", nil, errors.New("AI provider tool arguments are invalid")
		}
	}
	content, calls := providerToolCalls(payload)
	return content, calls, nil
}

// ErrToolCallCutOff means the model's output limit ended a turn in the middle
// of its tool calls; the arguments may be incomplete, so nothing runs.
var ErrToolCallCutOff = errorText("模型单次输出超出长度上限（思考过长或一次计划了太多工具调用），已自动重试仍未完成。请缩小问题范围、改用「标准」模式，或换用输出上限更高的模型")

// ErrEmptyAnswer means the model ended its turn with nothing but reasoning.
var ErrEmptyAnswer = errorText("模型只输出了思考过程，没有给出回答。请重试，或改用「标准」模式")

// decodeProviderTools preserves structured calls for gateways that stream even
// when stream=false. An incomplete stream cannot authorize execution.
func decodeProviderTools(reader io.Reader, contentType string, onContent ...func(string)) (map[string]any, error) {
	var content func(string)
	if len(onContent) > 0 {
		content = func(text string) {
			for _, callback := range onContent {
				callback(text)
			}
		}
	}
	return decodeProviderToolsStream(reader, contentType, content, nil)
}

// decodeProviderToolsStream is decodeProviderTools with separate callbacks for
// answer text and for the model's reasoning (reasoning_content / reasoning).
// Either callback may be nil.
func decodeProviderToolsStream(reader io.Reader, contentType string, onContent, onReasoning func(string)) (map[string]any, error) {
	return decodeProviderToolsStreamWatch(reader, contentType, onContent, onReasoning, nil)
}

// decodeProviderToolsStreamWatch also calls onToolCall once, when the first
// tool call starts streaming: its arguments can take seconds, with no text.
func decodeProviderToolsStreamWatch(reader io.Reader, contentType string, onContent, onReasoning func(string), onToolCall func()) (map[string]any, error) {
	if !strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		data, err := io.ReadAll(io.LimitReader(reader, maxProviderBody+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxProviderBody {
			return nil, errors.New("AI provider response exceeded its limit")
		}
		var response map[string]any
		if json.Unmarshal(data, &response) != nil {
			return nil, errors.New("AI provider response is not valid JSON")
		}
		return response, checkProviderFinish(response)
	}
	observer := streamObserver(reader)
	reader = io.LimitReader(reader, maxProviderBody+1)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	type toolParts struct{ id, name, args strings.Builder }
	parts := map[int]*toolParts{}
	var content strings.Builder
	done, finished := false, false
	finishReason := ""
	var frame providerEvent
	for scanner.Scan() {
		event, terminal, parseErr := frame.take(scanner.Bytes())
		if parseErr != nil {
			return nil, parseErr
		}
		if terminal {
			done = true
			break
		}
		if event == nil {
			continue
		}
		if observer != nil {
			observer.observe(event)
		}
		if event["error"] != nil {
			return nil, classifyStreamError(event["error"])
		}
		choice, err := providerChoice(event)
		if err != nil {
			return nil, err
		}
		if choice != nil {
			delta, _ := choice["delta"].(map[string]any)
			if finished && len(delta) > 0 {
				return nil, errIncompleteAnswer
			}
			if finish, ok := choice["finish_reason"].(string); ok && finish != "" {
				if finished && finishReason != finish {
					return nil, errIncompleteAnswer
				}
				finished = true
				finishReason = finish
			}
			// Drain the remaining usage snapshots without publishing a
			// refused terminal chunk or constructing calls from that chunk.
			if finishReason == "content_filter" || finishReason == "refusal" {
				continue
			}
			if thought := firstText(delta["reasoning_content"], delta["reasoning"]); thought != "" && onReasoning != nil {
				onReasoning(thought)
			}
			text := textValue(delta["content"])
			content.WriteString(text)
			if text != "" && onContent != nil {
				onContent(text)
			}
			calls, _ := delta["tool_calls"].([]any)
			if len(calls) > 0 && len(parts) == 0 && onToolCall != nil {
				onToolCall()
			}
			for _, rawCall := range calls {
				call, _ := rawCall.(map[string]any)
				index, ok := call["index"].(float64)
				if !ok || index < 0 || index > 31 || index != float64(int(index)) {
					return nil, errors.New("AI provider tool index is invalid")
				}
				part := parts[int(index)]
				if part == nil {
					part = &toolParts{}
					parts[int(index)] = part
				}
				// Some gateways repeat the id and name in every chunk; only the
				// arguments are streamed incrementally.
				if id := textValue(call["id"]); id != "" && part.id.Len() == 0 {
					part.id.WriteString(id)
				}
				fn, _ := call["function"].(map[string]any)
				if name := textValue(fn["name"]); name != "" && part.name.String() != name && !strings.HasSuffix(part.name.String(), name) {
					if part.name.Len() == 0 || !strings.HasPrefix(name, part.name.String()) {
						part.name.WriteString(name)
					} else {
						part.name.Reset()
						part.name.WriteString(name)
					}
				}
				part.args.WriteString(textValue(fn["arguments"]))
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	// A plain answer only needs the [DONE] marker (some gateways omit
	// finish_reason); tool calls additionally need an explicit finish.
	if !done {
		return nil, io.ErrUnexpectedEOF
	}
	if !finished && (len(parts) > 0 || content.Len() == 0) {
		return nil, errors.New("AI provider tool stream has no completion reason")
	}
	// Gateways end a tool-call turn with "tool_calls", "stop", "function_call"
	// or their own reasons; the calls are accepted whenever every one is
	// complete (checked below). A cut-off or filtered turn never runs a tool.
	// A turn the limit ended before any answer (the model spent it thinking)
	// is a cut-off too: retrying with more room is what helps.
	switch {
	case (finishReason == "length" || finishReason == "max_tokens") && (len(parts) > 0 || content.Len() == 0):
		return nil, ErrToolCallCutOff
	case finishReason == "length" || finishReason == "max_tokens" || finishReason == "content_filter" || finishReason == "refusal":
		return nil, errIncompleteAnswer
	}
	indices := make([]int, 0, len(parts))
	for index := range parts {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	calls := make([]any, 0, len(parts))
	for _, index := range indices {
		part := parts[index]
		var args map[string]any
		raw := strings.TrimSpace(part.args.String())
		if raw == "" {
			raw = "{}"
		}
		if part.id.Len() == 0 || part.name.Len() == 0 || json.Unmarshal([]byte(raw), &args) != nil || args == nil {
			return nil, errors.New("AI provider tool call is incomplete")
		}
		calls = append(calls, map[string]any{"id": part.id.String(), "type": "function", "function": map[string]any{"name": part.name.String(), "arguments": raw}})
	}
	return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content.String(), "tool_calls": calls}, "finish_reason": finishReason}}}, nil
}

// resolveToolName maps the name a model used to a registered tool. Models
// sometimes echo the MCP name instead of the function name, add a
// "functions." prefix or change case and separators; those still count.
func resolveToolName(toolNames map[string]string, name string) (string, bool) {
	if canonical, ok := toolNames[name]; ok {
		return canonical, true
	}
	key := normalizedToolName(name)
	for functionName, canonical := range toolNames {
		if key == normalizedToolName(functionName) || key == normalizedToolName(canonical) {
			return canonical, true
		}
	}
	return "", false
}

func normalizedToolName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{"functions.", "function.", "tools.", "mcp."} {
		name = strings.TrimPrefix(name, prefix)
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unknownToolHint tells the model which tool names exist after it called
// one that does not, so the retry is not the same request again.
func unknownToolHint(name string, toolNames map[string]string) string {
	names := make([]string, 0, len(toolNames))
	for functionName := range toolNames {
		names = append(names, functionName)
	}
	sort.Strings(names)
	return "（系统提示）上一次回复调用了不存在的工具「" + clipToolName(name) + "」，没有执行任何操作。只能使用以下工具名（区分大小写）：" + strings.Join(names, ", ") + "。请改用其中合适的工具，或直接基于已有信息回答。"
}

func clipToolName(name string) string {
	if len([]rune(name)) > 80 {
		return string([]rune(name)[:80]) + "…"
	}
	return name
}
