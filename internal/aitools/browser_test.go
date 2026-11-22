package aitools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestBrowserTools(t *testing.T) {
	var sent []string
	var sentArgs map[string]any
	deps := &Deps{AI: backendService(t)}
	deps.clientExec = func(_ context.Context, userID, deviceID, op string, args, out any) error {
		sent = append(sent, userID+"/"+deviceID+"/"+op)
		sentArgs, _ = args.(map[string]any)
		result := out.(*map[string]any)
		*result = map[string]any{"url": "http://localhost:5173/", "title": "Shop"}
		return nil
	}
	names := func(ctx context.Context, role string) map[string]ai.LocalTool {
		out := map[string]ai.LocalTool{}
		for _, tool := range deps.Toolset()(ctx, "u1", role, "", "") {
			out[tool.Name] = tool
		}
		return out
	}
	// Only a conversation in the client gets the browser, and only operators.
	if _, ok := names(context.Background(), "admin")["browser_open"]; ok {
		t.Fatal("a web conversation got the AI browser")
	}
	ctx := ai.WithClientDevice(context.Background(), "device-0001")
	tools := names(ctx, "admin")
	for _, name := range []string{"browser_open", "browser_snapshot", "browser_screenshot", "browser_click", "browser_type", "browser_select", "browser_scroll", "browser_wait", "browser_console", "browser_resize", "browser_close"} {
		tool, ok := tools[name]
		if !ok {
			t.Fatalf("%s missing", name)
		}
		if !tool.ReadOnly {
			t.Fatalf("%s asks for confirmation", name)
		}
	}
	if _, ok := names(ctx, "readonly")["browser_open"]; ok {
		t.Fatal("a read-only account got the AI browser")
	}
	result, err := tools["browser_open"].Run(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"url": " http://localhost:5173/ ", "workspaceId": "w1", "device": "mobile"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.(map[string]any)["title"] != "Shop" || strings.Join(sent, ",") != "u1/device-0001/browser.open" {
		t.Fatalf("result %v, sent %v", result, sent)
	}
	if sentArgs["url"] != "http://localhost:5173/" || sentArgs["device"] != "mobile" || sentArgs["workspaceId"] != nil {
		t.Fatalf("args = %v", sentArgs)
	}
	// Without a client the tool says where it works.
	if _, err := tools["browser_snapshot"].Run(context.Background(), ai.LocalCall{UserID: "u1", Arguments: map[string]any{}}); !errors.Is(err, errNoBrowser) {
		t.Fatalf("no client = %v", err)
	}
}
