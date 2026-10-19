package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A finished conversation is written up with every section, from the
// model's JSON; tool records reach the model and the tool list.
func TestBuildCaseWritesEverySection(t *testing.T) {
	var prompt string
	document := `{"title":"web01 数据库连接失败","summary":"MySQL socket 路径错误，已修复","background":"web01 数据库模块报 502","initiation":"恢复数据库模块访问","steps":[{"title":"检查服务","detail":"systemctl status mysqld","result":"运行中"},{"title":"核对 socket","detail":"查看 my.cnf","result":"socket 在 /tmp/mysql.sock"}],"problems":[{"problem":"root 无密码登录被拒","handling":"改用面板凭据"}],"resolved":["数据库模块恢复"],"unresolved":[],"conclusion":"修正 socket 配置后恢复","verification":"面板数据库页返回 200","followUps":["统一 socket 路径"],"knowledge":{"problem":"数据库模块 502","cause":"socket 路径不一致","solution":"在配置中指定 /tmp/mysql.sock"}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		prompt, _ = payload.Messages[len(payload.Messages)-1]["content"].(string)
		encoded, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "```json\n" + document + "\n```"}}}})
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write(encoded)
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	ctx := context.Background()
	conversation, _ := service.CreateConversation(ctx, "user-1", "数据库 502", "")
	if _, err := service.BuildCase(ctx, "user-1", conversation.ID, "", ""); err != ErrCaseTooShort {
		t.Fatalf("empty conversation: %v", err)
	}
	_, _ = service.AddMessage(ctx, "user-1", conversation.ID, Message{Role: "user", Content: "数据库模块 502，帮我修"})
	service.persistTool(ctx, "user-1", ChatRequest{ConversationID: conversation.ID}, "call-1", "host_exec", "success", map[string]any{"command": "systemctl status mysqld"}, 0)
	_, _ = service.AddMessage(ctx, "user-1", conversation.ID, Message{Role: "assistant", Content: "已修正 socket 配置"})
	result, err := service.BuildCase(ctx, "user-1", conversation.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "host_exec") || !strings.Contains(prompt, "systemctl status mysqld") {
		t.Fatalf("tool records missing from the prompt: %q", prompt)
	}
	for _, want := range []string{"## 一、背景", "## 二、立项", "## 三、处理步骤", "1. **检查服务**", "## 四、处理过程中遇到的问题", "root 无密码登录被拒", "## 五、已解决的问题", "## 六、最终结论", "## 七、验证方式", "## 八、后续建议", "host_exec"} {
		if !strings.Contains(result.Report.Content, want) {
			t.Fatalf("report lacks %q:\n%s", want, result.Report.Content)
		}
	}
	if result.Report.Kind != "case" || result.Report.Title != "web01 数据库连接失败" {
		t.Fatalf("report %+v", result.Report)
	}
	if result.Problem != "数据库模块 502" || !strings.Contains(result.Analysis, "socket 路径不一致") || !strings.Contains(result.Solution, "1. 检查服务") || !strings.Contains(result.Solution, "验证：") {
		t.Fatalf("knowledge problem=%q analysis=%q solution=%q", result.Problem, result.Analysis, result.Solution)
	}
}
