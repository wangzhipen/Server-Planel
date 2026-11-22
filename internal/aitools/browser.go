package aitools

import (
	"context"
	"errors"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// The AI browser (DA2): pages opened, read, clicked and photographed in a
// browser window of the Windows client the conversation runs in, through
// the client channel. The client decides which addresses it opens (this
// computer, the local network, workspace previews; outside sites only after
// asking the person) and the browser has none of the person's sign-ins, so
// these tools need no confirmation.

var errNoBrowser = errors.New("AI 浏览器只在 Server Panel 客户端里可用；网页版里请用 run_command 运行 curl，或用 web_fetch 检查页面")

const browserRefHelp = "要操作的元素编号（browser_snapshot 里方括号中的数字）"

func browserTarget(properties map[string]any) map[string]any {
	properties["ref"] = str(browserRefHelp)
	properties["text"] = str("没有编号时按元素上的文字找（按钮、链接、输入框的名称）")
	return properties
}

func (d *Deps) browserTools(operator bool) []ai.LocalTool {
	if !operator {
		return nil
	}
	device := map[string]any{"type": "string", "enum": []string{"mobile", "tablet", "desktop"}, "description": "模拟的屏幕：mobile=手机 390×844，tablet=平板 820×1180，desktop=窗口本身大小"}
	dark := map[string]any{"type": "boolean", "description": "true=深色模式（prefers-color-scheme: dark），false=浅色"}
	flag := func(text string) map[string]any { return map[string]any{"type": "boolean", "description": text} }
	return []ai.LocalTool{
		{Name: "browser_open", ReadOnly: true, Description: "在用户电脑上的 AI 浏览器里打开一个页面并等它加载完，返回地址、标题、HTTP 错误和页面报错。能打开：本机（localhost、127.0.0.1）、局域网地址、工作区预览（preview_start 返回的 /ai-preview/... 地址）；外部网站会先问用户。浏览器窗口用户看得见，不带用户的任何登录信息。改完前端后用它检查页面。只在客户端里可用。", Parameters: object(map[string]any{"url": str("地址，如 http://localhost:5173/、/ai-preview/<token>/ 或局域网地址"), "device": device, "dark": dark}, "url"), Run: d.browserOp("browser.open")},
		{Name: "browser_snapshot", ReadOnly: true, Description: "读 AI 浏览器当前页面：标题、文字结构，以及每个可操作元素（链接、按钮、输入框、下拉框、复选框）带编号 [n] 的一行描述。点击、输入前先调用拿到编号；页面变了编号要重新拿。", Parameters: object(map[string]any{"maxChars": integer("最多返回的字符数，默认 14000，最大 40000")}), Run: d.browserOp("browser.snapshot")},
		{Name: "browser_screenshot", ReadOnly: true, Description: "给 AI 浏览器当前页面截图（最长边 1600 像素），图片会直接给你看。检查布局、样式、显示错位时用；读文字和找按钮用 browser_snapshot 更快。", Parameters: object(map[string]any{"fullPage": flag("截整页（最高 8000 像素），默认只截可见部分")}), Run: d.browserOp("browser.screenshot")},
		{Name: "browser_click", ReadOnly: true, Description: "用真实的鼠标点击页面上的一个元素（先滚动到可见），等页面稳定后返回新的地址、标题和这次点击后出现的报错。", Parameters: object(browserTarget(map[string]any{})), Run: d.browserOp("browser.click")},
		{Name: "browser_type", ReadOnly: true, Description: "在输入框里输入文字（像键盘一样逐字输入，页面的事件都会触发），可先清空、输入后按回车提交；只填 key 时按一个键（Enter、Tab、Escape、Backspace、方向键等）。", Parameters: object(browserTarget(map[string]any{"value": str("要输入的文字"), "clear": flag("先清空原有内容"), "submit": flag("输入后按回车"), "key": str("输入后（或不输入时）按的键：Enter、Tab、Escape、Backspace、Delete、Space、ArrowUp/Down/Left/Right、Home、End、PageUp、PageDown")})), Run: d.browserOp("browser.type")},
		{Name: "browser_select", ReadOnly: true, Description: "在下拉框（select）里选一项，按选项的值或文字。", Parameters: object(browserTarget(map[string]any{"value": str("选项的值或显示文字")}), "value"), Run: d.browserOp("browser.select")},
		{Name: "browser_scroll", ReadOnly: true, Description: "滚动页面：滚到某个元素，或按方向滚动（up/down 一屏，top/bottom 到头）。", Parameters: object(browserTarget(map[string]any{"direction": enum("方向", "down", "up", "top", "bottom"), "amount": integer("滚动的像素数，默认约一屏")})), Run: d.browserOp("browser.scroll")},
		{Name: "browser_wait", ReadOnly: true, Description: "等页面上出现（或 gone=true 时消失）一段文字，最多 seconds 秒；不给文字就只等这么久。用于等加载、等提示出现。", Parameters: object(map[string]any{"text": str("要等的文字"), "gone": flag("等这段文字消失"), "seconds": integer("最多等多少秒，默认 10，最大 60")}), Run: d.browserOp("browser.wait")},
		{Name: "browser_console", ReadOnly: true, Description: "读 AI 浏览器的控制台：脚本错误（error）、失败或返回 4xx/5xx 的请求（network）、页面自己的日志（warn/info），以及被拦下的地址。默认只返回上次读取之后的新条目。检查前端改动是否引入报错时必用。", Parameters: object(map[string]any{"all": flag("返回保留的全部条目（最近 400 条）")}), Run: d.browserOp("browser.console")},
		{Name: "browser_resize", ReadOnly: true, Description: "切换页面看到的屏幕：手机、平板或桌面，深色或浅色模式。检查响应式布局和深色模式时用，切换后再截图。", Parameters: object(map[string]any{"device": device, "dark": dark}), Run: d.browserOp("browser.resize")},
		{Name: "browser_close", ReadOnly: true, Description: "关闭 AI 浏览器窗口（检查完、不再需要时）。", Parameters: object(map[string]any{}), Run: d.browserOp("browser.close")},
	}
}

// browserOp runs one browser operation on the computer the conversation
// runs in.
func (d *Deps) browserOp(op string) func(context.Context, ai.LocalCall) (any, error) {
	return func(ctx context.Context, call ai.LocalCall) (any, error) {
		device := ai.ClientDeviceOf(ctx)
		if device == "" {
			return nil, errNoBrowser
		}
		args := map[string]any{}
		for key, value := range call.Arguments {
			if key == "workspaceId" || key == "hostId" {
				continue
			}
			args[key] = value
		}
		if text, ok := args["url"].(string); ok {
			args["url"] = strings.TrimSpace(text)
		}
		var out map[string]any
		if err := d.clientOp(ctx, call.UserID, device, op, args, &out); err != nil {
			return nil, err
		}
		if out == nil {
			out = map[string]any{}
		}
		return out, nil
	}
}
