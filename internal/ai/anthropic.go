package ai

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// The AI engine speaks the OpenAI chat-completions dialect. anthropicTransport
// lets it use Anthropic's native Messages API as well: it rewrites each
// request to /v1/messages and turns the reply (streamed or not) back into
// OpenAI-shaped JSON, tool calls and usage included. Everything above the
// HTTP client stays unchanged.

const anthropicVersion = "2023-06-01"

// isAnthropicEndpoint selects the native adapter for api.anthropic.com and
// for any base URL ending in /messages (a proxy of the native API).
func isAnthropicEndpoint(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "anthropic.com" || strings.HasSuffix(host, ".anthropic.com") || strings.HasSuffix(strings.TrimRight(parsed.Path, "/"), "/messages")
}

// providerClientFor returns the shared provider client, wrapped with the
// Anthropic adapter when the base URL points at the native API.
func (s *Service) providerClientFor(baseURL string) *http.Client {
	client := s.providerClient()
	wrapped := *client
	inner := client.Transport
	if inner == nil {
		inner = http.DefaultTransport
	}
	if isAnthropicEndpoint(baseURL) {
		inner = anthropicTransport{inner: inner}
	}
	// Every request to the model is masked first (see privacy.go).
	wrapped.Transport = redactTransport{inner: inner, privacy: s.currentPrivacy}
	return &wrapped
}

// anthropicBase points a provider of the anthropic kind at the native
// Messages API even when its base URL is a proxy without /messages.
func anthropicBase(kind, baseURL string) string {
	if kind != KindAnthropic || isAnthropicEndpoint(baseURL) {
		return baseURL
	}
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/v1") {
		return trimmed + "/messages"
	}
	return trimmed + "/v1/messages"
}

type anthropicTransport struct{ inner http.RoundTripper }

func anthropicPath(path string) (string, bool) {
	path = strings.TrimRight(path, "/")
	switch {
	case strings.HasSuffix(path, "/messages/chat/completions"):
		return strings.TrimSuffix(path, "/chat/completions"), true
	case strings.HasSuffix(path, "/chat/completions"):
		return strings.TrimSuffix(path, "/chat/completions") + "/messages", true
	case strings.HasSuffix(path, "/messages/models"):
		return strings.TrimSuffix(path, "/messages/models") + "/models", false
	}
	return path, false
}

func (t anthropicTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	key := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
	clone.Header.Del("Authorization")
	clone.Header.Set("x-api-key", key)
	clone.Header.Set("anthropic-version", anthropicVersion)
	path, chat := anthropicPath(clone.URL.Path)
	copied := *clone.URL
	copied.Path = path
	clone.URL = &copied
	if !chat {
		return t.inner.RoundTrip(clone)
	}
	var payload map[string]any
	if request.Body != nil {
		data, err := io.ReadAll(io.LimitReader(request.Body, 64<<20))
		request.Body.Close()
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			return nil, err
		}
	}
	body, err := json.Marshal(anthropicRequest(payload))
	if err != nil {
		return nil, err
	}
	clone.Body = io.NopCloser(bytes.NewReader(body))
	clone.ContentLength = int64(len(body))
	clone.Header.Set("Content-Type", "application/json")
	response, err := t.inner.RoundTrip(clone)
	if err != nil || response.StatusCode < 200 || response.StatusCode >= 300 {
		return response, err
	}
	if strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		reader, writer := io.Pipe()
		source := response.Body
		go func() {
			defer source.Close()
			writer.CloseWithError(translateAnthropicStream(source, writer))
		}()
		response.Body = reader
		response.ContentLength = -1
		response.Header.Del("Content-Length")
		return response, nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxProviderBody))
	response.Body.Close()
	if err != nil {
		return nil, err
	}
	translated, err := translateAnthropicMessage(data)
	if err != nil {
		return nil, err
	}
	response.Body = io.NopCloser(bytes.NewReader(translated))
	response.ContentLength = int64(len(translated))
	response.Header.Set("Content-Type", "application/json")
	response.Header.Del("Content-Length")
	return response, nil
}

func anthropicRequest(payload map[string]any) map[string]any {
	out := map[string]any{"model": payload["model"]}
	if streaming, _ := payload["stream"].(bool); streaming {
		out["stream"] = true
	}
	limit := 4096
	for _, key := range []string{"max_tokens", "max_completion_tokens"} {
		if value, ok := payload[key].(float64); ok && value > 0 {
			limit = int(value)
			break
		}
	}
	out["max_tokens"] = limit
	if value, ok := payload["temperature"].(float64); ok {
		out["temperature"] = value
	}
	var system []string
	messages := []map[string]any{}
	push := func(role string, blocks []any) {
		if len(blocks) == 0 {
			return
		}
		// The Messages API wants alternating roles; merge neighbours.
		if n := len(messages); n > 0 && messages[n-1]["role"] == role {
			messages[n-1]["content"] = append(messages[n-1]["content"].([]any), blocks...)
			return
		}
		messages = append(messages, map[string]any{"role": role, "content": blocks})
	}
	raw, _ := payload["messages"].([]any)
	for _, item := range raw {
		message, _ := item.(map[string]any)
		role, _ := message["role"].(string)
		switch role {
		case "system":
			if text := contentText(message["content"]); text != "" {
				system = append(system, text)
			}
		case "user":
			push("user", anthropicBlocks(message["content"]))
		case "assistant":
			blocks := []any{}
			if text := contentText(message["content"]); strings.TrimSpace(text) != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": text})
			}
			calls, _ := message["tool_calls"].([]any)
			for _, rawCall := range calls {
				call, _ := rawCall.(map[string]any)
				fn, _ := call["function"].(map[string]any)
				input := map[string]any{}
				if arguments, ok := fn["arguments"].(string); ok && arguments != "" {
					_ = json.Unmarshal([]byte(arguments), &input)
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": call["id"], "name": fn["name"], "input": input})
			}
			push("assistant", blocks)
		case "tool":
			push("user", []any{map[string]any{"type": "tool_result", "tool_use_id": message["tool_call_id"], "content": contentText(message["content"])}})
		}
	}
	if len(messages) == 0 || messages[0]["role"] != "user" {
		messages = append([]map[string]any{{"role": "user", "content": []any{map[string]any{"type": "text", "text": "（继续）"}}}}, messages...)
	}
	out["messages"] = messages
	if len(system) > 0 {
		// A cache breakpoint on the system prompt (and on the tool list below)
		// lets every later round of a tool loop reuse the long fixed prefix.
		out["system"] = []any{map[string]any{"type": "text", "text": strings.Join(system, "\n\n"), "cache_control": map[string]any{"type": "ephemeral"}}}
	}
	if tools, ok := payload["tools"].([]any); ok && len(tools) > 0 {
		converted := make([]any, 0, len(tools))
		for _, rawTool := range tools {
			tool, _ := rawTool.(map[string]any)
			fn, _ := tool["function"].(map[string]any)
			schema := fn["parameters"]
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			converted = append(converted, map[string]any{"name": fn["name"], "description": fn["description"], "input_schema": schema})
		}
		converted[len(converted)-1].(map[string]any)["cache_control"] = map[string]any{"type": "ephemeral"}
		out["tools"] = converted
		out["tool_choice"] = map[string]any{"type": "auto"}
		if choice, ok := payload["tool_choice"].(map[string]any); ok {
			if fn, ok := choice["function"].(map[string]any); ok && textValue(fn["name"]) != "" {
				out["tool_choice"] = map[string]any{"type": "tool", "name": fn["name"]}
			}
		}
	}
	return out
}

func contentText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		var parts []string
		for _, item := range typed {
			part, _ := item.(map[string]any)
			if text, ok := part["text"].(string); ok {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func anthropicBlocks(value any) []any {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			typed = " "
		}
		return []any{map[string]any{"type": "text", "text": typed}}
	case []any:
		blocks := []any{}
		for _, item := range typed {
			part, _ := item.(map[string]any)
			switch part["type"] {
			case "text":
				blocks = append(blocks, map[string]any{"type": "text", "text": part["text"]})
			case "image_url":
				image, _ := part["image_url"].(map[string]any)
				address, _ := image["url"].(string)
				if mime, data, ok := splitDataURL(address); ok {
					blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": mime, "data": data}})
				}
			}
		}
		return blocks
	}
	return nil
}

func anthropicFinish(reason string) string {
	switch reason {
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "":
		return ""
	}
	return "stop"
}

// translateAnthropicStream rewrites Messages API events as OpenAI chunks.
func translateAnthropicStream(source io.Reader, target io.Writer) error {
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	emit := func(value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(target, "data: %s\n\n", data)
		return err
	}
	chunk := func(delta map[string]any, finish string) map[string]any {
		choice := map[string]any{"index": 0, "delta": delta}
		if finish != "" {
			choice["finish_reason"] = finish
		}
		return map[string]any{"choices": []any{choice}}
	}
	toolIndex := map[float64]int{}
	var inputTokens, outputTokens, cachedTokens, createdTokens float64
	var frame providerEvent
	for scanner.Scan() {
		event, terminal, parseErr := frame.take(scanner.Bytes())
		if parseErr != nil {
			return parseErr
		}
		if terminal {
			break
		}
		if event == nil {
			continue
		}
		var err error
		switch event["type"] {
		case "message_start":
			message, _ := event["message"].(map[string]any)
			usage, _ := message["usage"].(map[string]any)
			inputTokens, _ = usage["input_tokens"].(float64)
			createdTokens, _ = usage["cache_creation_input_tokens"].(float64)
			inputTokens += createdTokens
			if cached, ok := usage["cache_read_input_tokens"].(float64); ok {
				inputTokens += cached
				cachedTokens = cached
			}
		case "content_block_start":
			block, _ := event["content_block"].(map[string]any)
			if block["type"] == "tool_use" {
				index, _ := event["index"].(float64)
				position := len(toolIndex)
				toolIndex[index] = position
				err = emit(chunk(map[string]any{"tool_calls": []any{map[string]any{"index": position, "id": block["id"], "type": "function", "function": map[string]any{"name": block["name"], "arguments": ""}}}}, ""))
			}
		case "content_block_delta":
			delta, _ := event["delta"].(map[string]any)
			switch delta["type"] {
			case "text_delta":
				err = emit(chunk(map[string]any{"content": delta["text"]}, ""))
			case "thinking_delta":
				err = emit(chunk(map[string]any{"reasoning_content": delta["thinking"]}, ""))
			case "input_json_delta":
				index, _ := event["index"].(float64)
				err = emit(chunk(map[string]any{"tool_calls": []any{map[string]any{"index": toolIndex[index], "function": map[string]any{"arguments": delta["partial_json"]}}}}, ""))
			}
		case "message_delta":
			delta, _ := event["delta"].(map[string]any)
			usage, _ := event["usage"].(map[string]any)
			outputTokens, _ = usage["output_tokens"].(float64)
			reason, _ := delta["stop_reason"].(string)
			if finish := anthropicFinish(reason); finish != "" {
				err = emit(chunk(map[string]any{}, finish))
			}
		case "message_stop":
			if err = emit(map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": inputTokens, "completion_tokens": outputTokens, "total_tokens": inputTokens + outputTokens, "prompt_cache_hit_tokens": cachedTokens, "cache_creation_input_tokens": createdTokens}}); err == nil {
				_, err = io.WriteString(target, "data: [DONE]\n\n")
			}
		case "error":
			err = emit(map[string]any{"error": event["error"]})
		}
		if err != nil {
			return err
		}
	}
	return scanner.Err()
}

func translateAnthropicMessage(data []byte) ([]byte, error) {
	var message struct {
		Content []struct {
			Type     string         `json:"type"`
			Text     string         `json:"text"`
			Thinking string         `json:"thinking"`
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Input    map[string]any `json:"input"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			CacheRead    float64 `json:"cache_read_input_tokens"`
			CacheWrite   float64 `json:"cache_creation_input_tokens"`
			InputTokens  float64 `json:"input_tokens"`
			OutputTokens float64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &message); err != nil {
		return nil, err
	}
	var text, thinking strings.Builder
	calls := []any{}
	for _, block := range message.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "thinking":
			thinking.WriteString(block.Thinking)
		case "tool_use":
			arguments, _ := json.Marshal(block.Input)
			calls = append(calls, map[string]any{"id": block.ID, "type": "function", "function": map[string]any{"name": block.Name, "arguments": string(arguments)}})
		}
	}
	reply := map[string]any{"role": "assistant", "content": text.String()}
	if thinking.Len() > 0 {
		reply["reasoning_content"] = thinking.String()
	}
	if len(calls) > 0 {
		reply["tool_calls"] = calls
	}
	message.Usage.InputTokens += message.Usage.CacheRead + message.Usage.CacheWrite
	return json.Marshal(map[string]any{
		"choices": []any{map[string]any{"index": 0, "message": reply, "finish_reason": anthropicFinish(message.StopReason)}},
		"usage":   map[string]any{"prompt_cache_hit_tokens": message.Usage.CacheRead, "cache_creation_input_tokens": message.Usage.CacheWrite, "prompt_tokens": message.Usage.InputTokens, "completion_tokens": message.Usage.OutputTokens, "total_tokens": message.Usage.InputTokens + message.Usage.OutputTokens},
	})
}
