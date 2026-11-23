package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
)

const (
	maxChatImages             = 4
	maxConversationImageBytes = 32 << 20
	maxChatImageBytes         = 6 << 20 // per data URL, base64 included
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
	// Prefer recent screenshots; old attachments stay in the transcript but
	// cannot expand one provider request beyond four images / 24MiB.
	count := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i]["role"] != "user" {
			continue
		}
		var images []string
		_ = json.Unmarshal([]byte(messages[i]["images"]), &images)
		if i == last && len(input.Images) > 0 {
			images = input.Images
		}
		if len(images) == 0 || !validImages(images) {
			continue
		}
		if count+len(images) > maxChatImages {
			out[i]["content"] = messages[i]["content"] + "\n[历史截图未附带：超过本次图片数量限制]"
			continue
		}
		parts := []any{map[string]any{"type": "text", "text": messages[i]["content"] + imageNote}}
		for _, img := range images {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}})
		}
		out[i]["content"] = parts
		count += len(images)
	}
	return out
}

// Only owned, persisted images may enter historical context. The browser
// sends text history, not repeated base64 data or another user's image IDs.
func (s *Service) restoreConversationImages(ctx context.Context, userID string, input *ChatRequest) error {
	for i := range input.Messages {
		input.Messages[i].Images = nil
	}
	if input.ConversationID == "" || len(input.Messages) < 2 {
		return nil
	}
	if _, err := getConversation(ctx, s.db, userID, input.ConversationID); err != nil {
		return ErrNotFound
	}
	replacedID := ""
	if input.Regenerate {
		var id, text string
		err := s.db.QueryRowContext(ctx, `SELECT id,content FROM ai_messages WHERE conversation_id=? AND role='user' ORDER BY created_at DESC,id DESC LIMIT 1`, input.ConversationID).Scan(&id, &text)
		if err == nil && text == input.Messages[len(input.Messages)-1].Content {
			replacedID = id
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT content,images_json FROM ai_messages WHERE conversation_id=? AND role='user' AND id<>? AND id<>? ORDER BY created_at DESC,id DESC LIMIT 40`, input.ConversationID, requestMessageID(userID, input.ConversationID, input.RequestID, "user"), replacedID)
	if err != nil {
		return err
	}
	defer rows.Close()
	next := len(input.Messages) - 2
	for rows.Next() {
		var text, encoded string
		if err := rows.Scan(&text, &encoded); err != nil {
			return err
		}
		for i := next; i >= 0; i-- {
			if input.Messages[i].Role == "user" && input.Messages[i].Content == text {
				var images []string
				if json.Unmarshal([]byte(encoded), &images) == nil && validImages(images) {
					input.Messages[i].Images = images
				}
				next = i - 1
				break
			}
		}
	}
	return rows.Err()
}

// imageNote goes with pictures: a model that cannot see them says so instead
// of guessing what they show.
const imageNote = "\n\n（这条消息附带了图片。如果你看不到图片内容，直接告诉用户你看不到、建议换一个能看图的模型，不要猜测图里是什么。）"

// imageDroppedNote replaces pictures a model refused.
const imageDroppedNote = "\n[附带的图片没有发给你：当前模型不接受图片。请告诉用户你看不到图片，建议换一个能看图的模型，不要猜测图里是什么。]"

// stripImages turns every message part that is a picture into a note, and
// reports whether there was any.
func stripImages(messages []map[string]any) bool {
	stripped := false
	for _, message := range messages {
		parts, ok := message["content"].([]any)
		if !ok {
			continue
		}
		var text strings.Builder
		images := 0
		for _, raw := range parts {
			part, _ := raw.(map[string]any)
			switch part["type"] {
			case "text":
				value, _ := part["text"].(string)
				text.WriteString(strings.TrimSuffix(value, imageNote))
			case "image_url":
				images++
			}
		}
		if images == 0 {
			continue
		}
		stripped = true
		message["content"] = text.String() + imageDroppedNote
	}
	return stripped
}

// noteNoVision records that a model refused pictures, keeping what else is
// known about it (it answered with tools, so those work).
func (s *Service) noteNoVision(ctx context.Context, providerID, model string) {
	report, known := s.ProviderCapability(ctx, providerID, model)
	if !known {
		report = CapabilityReport{Provider: providerID, Model: model, Chat: true, Stream: true, Tools: true}
	}
	report.Provider, report.Model, report.Vision = providerID, model, false
	_ = s.SaveProviderCapability(ctx, report)
}
