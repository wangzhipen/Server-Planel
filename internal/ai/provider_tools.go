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

func validatedProviderToolCalls(payload map[string]any) (string, []providerToolCall, error) {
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
		return response, nil
	}
	reader = io.LimitReader(reader, maxProviderBody+1)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	type toolParts struct{ id, name, args strings.Builder }
	parts := map[int]*toolParts{}
	var content strings.Builder
	done, finished := false, false
	finishReason := ""
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			done = true
			break
		}
		var event map[string]any
		if json.Unmarshal([]byte(data), &event) != nil {
			return nil, errors.New("AI provider stream contains invalid JSON")
		}
		if event["error"] != nil {
			return nil, errors.New("AI provider stream failed")
		}
		choices, _ := event["choices"].([]any)
		for _, raw := range choices {
			choice, _ := raw.(map[string]any)
			if idx, ok := choice["index"].(float64); ok && idx != 0 {
				continue
			}
			if finish, ok := choice["finish_reason"].(string); ok && finish != "" {
				finished = true
				finishReason = finish
			}
			delta, _ := choice["delta"].(map[string]any)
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
	if !done || (!finished && (len(parts) > 0 || content.Len() == 0)) {
		return nil, errors.New("AI provider tool stream ended before completion")
	}
	// Gateways end a tool-call turn with "tool_calls", "stop", "function_call"
	// or their own reasons; the calls are accepted whenever every one is
	// complete (checked below). A cut-off or filtered turn never runs a tool.
	// A turn the limit ended before any answer (the model spent it thinking)
	// is a cut-off too: retrying with more room is what helps.
	switch {
	case finishReason == "length" && (len(parts) > 0 || content.Len() == 0):
		return nil, ErrToolCallCutOff
	case finishReason == "content_filter" && len(parts) > 0:
		return nil, errors.New("AI provider filtered the tool call")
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
