package ai

import (
	"encoding/base64"
	"strings"
)

const (
	maxChatImages     = 4
	maxChatImageBytes = 6 << 20 // per data URL, base64 included
)

var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

// validImages checks the screenshots attached to a turn: at most four
// base64 data URLs of a common image type. Remote URLs are refused so the
// provider never fetches an address chosen by the browser.
func validImages(images []string) bool {
	if len(images) > maxChatImages {
		return false
	}
	for _, image := range images {
		mime, data, ok := splitDataURL(image)
		if !ok || !imageTypes[mime] || len(image) > maxChatImageBytes {
			return false
		}
		if _, err := base64.StdEncoding.DecodeString(data); err != nil {
			return false
		}
	}
	return true
}

func splitDataURL(value string) (string, string, bool) {
	rest, found := strings.CutPrefix(value, "data:")
	if !found {
		return "", "", false
	}
	header, data, found := strings.Cut(rest, ",")
	if !found {
		return "", "", false
	}
	mime, found := strings.CutSuffix(header, ";base64")
	if !found {
		return "", "", false
	}
	return strings.ToLower(mime), data, true
}

// providerMessagesWithImages converts the built context to the provider
// message list and attaches this turn's images to the last user message in
// the OpenAI content-part form (Anthropic gets them converted later).
func providerMessagesWithImages(messages []map[string]string, input ChatRequest) []map[string]any {
	out := make([]map[string]any, 0, len(messages)+6)
	last := -1
	for index, message := range messages {
		out = append(out, map[string]any{"role": message["role"], "content": message["content"]})
		if message["role"] == "user" {
			last = index
		}
	}
	if len(input.Images) == 0 || last < 0 {
		return out
	}
	parts := []any{map[string]any{"type": "text", "text": messages[last]["content"]}}
	for _, image := range input.Images {
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": image}})
	}
	out[last]["content"] = parts
	return out
}
