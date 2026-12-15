package ai

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

var lightChat atomic.Bool

// SetLightChat turns routing of short read-only questions to the light
// model on or off (system settings → AI).
func SetLightChat(on bool) { lightChat.Store(on) }

// LightChat reports whether short read-only questions go to the light model.
func LightChat() bool { return lightChat.Load() }

// heavyQuestion marks a question that changes something, needs
// troubleshooting or reasoning, or carries on earlier work: those stay on
// the conversation's model.
var heavyQuestion = regexp.MustCompile(`(?i)(修改|改成|改为|删除|删掉|安装|卸载|部署|发布|重启|启动|停止|停掉|配置|设置|创建|新建|升级|更新|迁移|修复|排查|诊断|分析|优化|编写|写一|执行|运行|备份|恢复|回滚|扩容|清理|生成|测试|为什么|怎么回事|原因|继续|全部|完整|\b(change|delete|remove|install|uninstall|deploy|restart|start|stop|configure|set up|create|upgrade|update|migrate|fix|debug|troubleshoot|diagnose|analy[sz]e|optimi[sz]e|write|run|execute|backup|restore|roll ?back|clean|generate|test|why|continue)\b)`)

// lightQuestion is a short question that only asks to look something up.
func lightQuestion(text string, images int) bool {
	text = strings.TrimSpace(text)
	length := utf8.RuneCountInString(text)
	// Very short replies ("好的", "ok", "可以") answer earlier work.
	return images == 0 && length > 6 && length <= 120 && !strings.Contains(text, "\n") && !heavyQuestion.MatchString(text)
}

// lightChatTarget is the light model for this turn, when light chat is on,
// a light model is set and answers, the turn is a short read-only question,
// and the person kept the default model in standard or fast mode.
func (s *Service) lightChatTarget(ctx context.Context, input ChatRequest, providerID, question string) (string, string, bool) {
	if !LightChat() || NormalizeMode(input.Mode, input.Reasoning) == ModeDeep || !lightQuestion(question, len(input.Images)) {
		return "", "", false
	}
	if model := strings.TrimSpace(input.Model); model != "" {
		if _, defaultName := DefaultModel(); model != defaultName {
			if _, _, providerDefault, _, err := s.resolveProvider(ctx, providerID); err != nil || model != providerDefault {
				return "", "", false
			}
		}
	}
	wantProvider, wantModel := LightModel()
	if wantModel == "" {
		return "", "", false
	}
	if wantProvider == "" {
		wantProvider = providerID
	}
	if _, key, _, _, err := s.resolveProvider(ctx, wantProvider); err != nil || strings.TrimSpace(key) == "" {
		return "", "", false
	}
	return wantProvider, wantModel, true
}
