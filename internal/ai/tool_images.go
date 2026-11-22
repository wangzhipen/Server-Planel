package ai

import (
	"context"
	"strings"
)

// Screenshots from tools (DA2): the AI browser's browser_screenshot returns
// the picture as a data URL under ToolImageKey. Chat APIs take images only in
// user messages, so the picture is taken out of the tool result (which keeps
// a short note) and shown to the model in a user message after the round's
// tool results. Only the newest few stay in the conversation sent to the
// model; the transcript and the stored tool result never carry them.

// ToolImageKey is where a tool result carries a screenshot (a data URL).
const ToolImageKey = "screenshot"

const (
	keptToolImages = 3
	toolImageMark  = " 的截图]"
)

// isToolImage reports whether a message is a screenshot shown after a tool.
func isToolImage(message map[string]any) (string, bool) {
	parts, ok := message["content"].([]any)
	if message["role"] != "user" || !ok || len(parts) != 2 {
		return "", false
	}
	first, _ := parts[0].(map[string]any)
	text, _ := first["text"].(string)
	second, _ := parts[1].(map[string]any)
	return text, strings.HasPrefix(text, "[") && strings.HasSuffix(text, toolImageMark) && second["type"] == "image_url"
}

// takeToolImage removes a screenshot from a tool result and returns it.
func takeToolImage(value any) (any, string) {
	object, ok := value.(map[string]any)
	if !ok {
		return value, ""
	}
	image, _ := object[ToolImageKey].(string)
	if image == "" {
		return value, ""
	}
	out := make(map[string]any, len(object))
	for key, item := range object {
		if key != ToolImageKey {
			out[key] = item
		}
	}
	if !validImages([]string{image}) {
		out["screenshotNote"] = "截图格式无效，未附带"
		return out, ""
	}
	out["screenshotNote"] = "截图已作为图片附在本轮工具结果之后"
	return out, image
}

// toolImageMessage shows a screenshot to the model.
func toolImageMessage(tool, image string) map[string]any {
	return map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "[" + tool + toolImageMark},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": image}},
	}}
}

// dropOldToolImages keeps only the newest screenshots in the conversation
// sent to the model; older ones become a line of text.
func dropOldToolImages(messages []map[string]any) {
	seen := 0
	for i := len(messages) - 1; i >= 0; i-- {
		label, ok := isToolImage(messages[i])
		if !ok {
			continue
		}
		seen++
		if seen <= keptToolImages {
			continue
		}
		text := strings.TrimSuffix(label, "]") + "，已省略]"
		messages[i] = map[string]any{"role": "user", "content": text}
	}
}

// seesImages reports whether the model may be sent pictures: unless a
// capability probe found it cannot.
func (s *Service) seesImages(ctx context.Context, providerID, model string) bool {
	capability, known := s.ProviderCapability(ctx, providerID, model)
	return !known || capability.Vision
}
