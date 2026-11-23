package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const tinyJPEG = "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAEBAQ=="

func TestToolImages(t *testing.T) {
	result, image := takeToolImage(map[string]any{"url": "http://localhost/", ToolImageKey: tinyJPEG})
	object := result.(map[string]any)
	if image != tinyJPEG || object[ToolImageKey] != nil || object["url"] != "http://localhost/" || object["screenshotNote"] == nil {
		t.Fatalf("took %q from %v", image, object)
	}
	if _, image := takeToolImage(map[string]any{ToolImageKey: "https://evil.example/x.png"}); image != "" {
		t.Fatal("a remote image was taken")
	}
	if same, image := takeToolImage("text"); same != "text" || image != "" {
		t.Fatal("changed a text result")
	}
	messages := []map[string]any{{"role": "system", "content": "s"}}
	for i := 0; i < 5; i++ {
		messages = append(messages, map[string]any{"role": "tool", "tool_call_id": "c", "content": "{}"}, toolImageMessage("browser_screenshot", tinyJPEG))
	}
	dropOldToolImages(messages)
	kept, dropped := 0, 0
	for _, message := range messages {
		if _, ok := isToolImage(message); ok {
			kept++
		} else if text, _ := message["content"].(string); strings.Contains(text, "已省略") {
			dropped++
		}
	}
	if kept != keptToolImages || dropped != 5-keptToolImages {
		t.Fatalf("kept %d, dropped %d", kept, dropped)
	}
	// The Messages API gets the picture inside the user turn after the tool result.
	converted := anthropicPayloadForTest(t, messages[len(messages)-2:])
	if !strings.Contains(converted, `"tool_result"`) || !strings.Contains(converted, `"image"`) {
		t.Fatalf("anthropic payload = %s", converted)
	}
}

func anthropicPayloadForTest(t *testing.T, messages []map[string]any) string {
	t.Helper()
	raw := []any{map[string]any{"role": "user", "content": "看看页面"}, map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "c", "type": "function", "function": map[string]any{"name": "browser_screenshot", "arguments": "{}"}}}}}
	for _, message := range messages {
		raw = append(raw, message)
	}
	encoded, err := json.Marshal(anthropicRequest(map[string]any{"model": "x", "messages": raw}))
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// Acceptance 2026-11-23 (bug 27): a model is told to say when it cannot see
// a picture; when it refuses one, the pictures are dropped with a note and
// the model is remembered as one that does not see images.
func TestImagesRefusedByModel(t *testing.T) {
	messages := providerMessagesWithImages([]map[string]string{{"role": "user", "content": "图里写的是什么？"}}, ChatRequest{Images: []string{"data:image/png;base64,iVBORw0KGgo="}})
	parts := messages[0]["content"].([]any)
	if text := parts[0].(map[string]any)["text"].(string); !strings.Contains(text, "看不到图片内容") {
		t.Fatalf("no note for the model: %q", text)
	}
	messages = append(messages, toolImageMessage("browser_screenshot", "data:image/png;base64,iVBORw0KGgo="))
	if !stripImages(messages) {
		t.Fatal("pictures were not found")
	}
	for _, message := range messages {
		text, ok := message["content"].(string)
		if !ok || !strings.Contains(text, "当前模型不接受图片") {
			t.Fatalf("message still carries a picture: %#v", message["content"])
		}
	}
	if stripImages(messages) {
		t.Fatal("a second pass finds nothing")
	}
	service := NewService(streamTestDB(t), Config{})
	ctx := context.Background()
	if !service.seesImages(ctx, "p1", "m1") {
		t.Fatal("an unknown model may be sent pictures")
	}
	service.noteNoVision(ctx, "p1", "m1")
	if service.seesImages(ctx, "p1", "m1") {
		t.Fatal("a model that refused pictures is not sent them again")
	}
	if report, known := service.ProviderCapability(ctx, "p1", "m1"); !known || !report.Tools || !report.Chat {
		t.Fatalf("tools must stay usable: %+v", report)
	}
}
