package ai

import (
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
