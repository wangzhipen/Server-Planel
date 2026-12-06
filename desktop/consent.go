package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// What a panel's pages may ask of this computer. A page that a panel serves
// could carry an injected script (a stored XSS in the panel, a compromised
// panel), so everything the bridge and the gateway's local routes offer is
// sorted into tiers, and the ones that reach beyond the client's own windows
// need a native confirmation that names the panel asking. See
// docs/desktop-threat-model.md.

const (
	// tierWindow acts only on the client's own windows and state.
	tierWindow = "window"
	// tierBounded acts on this computer, but only within what the user chose
	// natively (a folder picked in Windows' dialog, a signed update, an
	// http(s) link opened in the browser).
	tierBounded = "bounded"
	// tierSensitive needs a native confirmation (see capabilities).
	tierSensitive = "sensitive"
)

// bridgeTiers classifies every message the page may post. A message missing
// here is dropped (TestEveryBridgeMessageHasATier keeps the two in step).
var bridgeTiers = map[string]string{
	"ready": tierWindow, "title": tierWindow, "drag": tierWindow, "resize": tierWindow, "min": tierWindow,
	"max": tierWindow, "close": tierWindow, "sysmenu": tierWindow, "fullscreen": tierWindow, "quit": tierWindow,
	"closeChoice": tierWindow, "closeAck": tierWindow, "closeOK": tierWindow, "closeCancel": tierWindow,
	"theme": tierWindow, "lang": tierWindow, "notify": tierWindow, "aiNotice": tierWindow, "aiDecided": tierWindow, "aiNoticeGone": tierWindow, "alertGone": tierWindow, "alerts": tierWindow,
	"uploadProgress": tierWindow, "trayStatus": tierWindow, "trayDuty": tierWindow, "trayWaiting": tierWindow, "trayPending": tierWindow, "pendingDone": tierWindow, "quickContinue": tierWindow, "panelPage": tierWindow, "window": tierWindow,
	"windowPrepare": tierWindow, "windowCommit": tierWindow, "pin": tierWindow, "paletteClosed": tierWindow,
	"hotkeyRecording": tierWindow, "adopt": tierWindow, "newWindow": tierWindow, "showConnect": tierWindow,
	"cancelConnect": tierWindow, "openPanel": tierWindow, "switchPanel": tierWindow, "recent": tierWindow,
	"mute": tierWindow, "lockNow": tierWindow, "unlock": tierWindow, "testHello": tierWindow,
	"openMini": tierWindow, "overview": tierWindow, "checkUpdate": tierWindow, "saveCancel": tierWindow,
	"saveCopy": tierWindow, "localEditSaved": tierWindow, "localEditStop": tierWindow,
	"forwardDelete": tierWindow, "localRootRemove": tierWindow, "aiFolderRemove": tierWindow, "aiBrowserShow": tierWindow, "aiRefresh": tierWindow, "aiSiteForget": tierWindow, "aiTermClose": tierWindow, "aiAgentsOpen": tierWindow, "aiExtensionsOpen": tierWindow, "lockSignOut": tierWindow,
	"grantRevoke": tierWindow, "zoomStep": tierWindow,

	"saveFile": tierBounded, "localRootAdd": tierBounded, "aiFolderAdd": tierBounded, "aiPickImages": tierBounded, "pickFiles": tierBounded, "saveReveal": tierBounded, "aiReveal": tierBounded, "external": tierBounded,
	"openLogs": tierBounded, "exportDiagnostics": tierBounded, "revealDiagnostics": tierBounded,
	"downloadUpdate": tierBounded, "applyUpdate": tierBounded, "rollbackUpdate": tierBounded,
	"certLook": tierBounded, "certTrust": tierBounded, "connect": tierBounded, "removePanel": tierBounded,
	"panelEdit": tierBounded, "addressUse": tierBounded, "addressRemove": tierBounded, "set": tierBounded,

	"mstsc": tierSensitive, "editLocal": tierSensitive, "forwardSave": tierSensitive,
	"forwardToggle": tierSensitive, "addressAdd": tierSensitive, "clientTool": tierSensitive,
}

// Capability is one sensitive ability. Remembered ones are asked once per
// panel and kept until revoked; the others are asked every time.
type Capability struct {
	ID         string
	Remembered bool
	Zh, En     string
}

var capabilities = map[string]Capability{
	"shell":         {ID: "shell", Remembered: true, Zh: "打开这台电脑的本机终端（可以运行任何命令）", En: "open a terminal on this computer (it can run any command)"},
	"files":         {ID: "files", Remembered: true, Zh: "读取你授权给客户端的本机文件夹", En: "read the folders on this computer you gave the client"},
	"launch":        {ID: "launch", Remembered: true, Zh: "在这台电脑上启动程序（远程桌面、本机编辑器）", En: "start programs on this computer (Remote Desktop, a local editor)"},
	"lab":           {ID: "lab", Remembered: true, Zh: "管理本机虚拟机实验室（创建、删除虚拟机，在虚拟机里运行命令）", En: "manage this computer's VM lab (create and delete machines, run commands in them)"},
	"emergencySsh":  {ID: "emergencySsh", Zh: "在这台电脑上保存或删除应急 SSH 主机和密钥（密钥只存在本机，只有当前 Windows 账户能解开）", En: "save or remove emergency SSH hosts and keys on this computer (keys stay on this computer and only this Windows account can open them)"},
	"forward":       {ID: "forward", Zh: "在这台电脑上打开一个端口转发", En: "open a port forward on this computer"},
	"address":       {ID: "address", Zh: "改变客户端连接这个面板所用的地址", En: "change the address the client reaches this panel at"},
	"proxy":         {ID: "proxy", Zh: "改变客户端连接面板所用的代理", En: "change the proxy the client reaches panels through"},
	"lock":          {ID: "lock", Zh: "放宽客户端的锁定设置", En: "relax the client's lock settings"},
	"diagnostics":   {ID: "diagnostics", Zh: "把这台电脑上客户端的诊断信息（已去掉地址、账号和密钥的日志和连接检查）上传到这个面板", En: "upload the client's diagnostics from this computer (logs and connection checks, without addresses, accounts or secrets) to this panel"},
	"import":        {ID: "import", Zh: "读取这台电脑上 SSH 配置、PuTTY 或 Xshell 会话里的主机名和端口（不读用户名、密钥和口令）", En: "read host names and ports from this computer's SSH config, PuTTY or Xshell sessions (no user names, keys or passwords)"},
	"agent":         {ID: "agent", Zh: "让面板的 AI 在这台电脑上做一件事（不能运行任意命令）", En: "let the panel's AI do one thing on this computer (it cannot run arbitrary commands)"},
	"aiBrowserSite": {ID: "aiBrowserSite", Zh: "让 AI 浏览器打开一个外部网站（AI 会读取这个网站的页面；浏览器不带你的登录信息，允许后客户端运行期间这个网站不再询问）", En: "let the AI browser open an outside site (the assistant reads its pages; the browser has none of your sign-ins, and the site is not asked about again while the client runs)"},
	"panelCopy":     {ID: "panelCopy", Zh: "每天把这个面板的加密备份保存到这台电脑，并定期在临时虚拟机里试着恢复（演练结束后删除虚拟机）", En: "keep encrypted backups of this panel on this computer, fetched every day, and now and then restore one in a throwaway virtual machine (deleted afterwards)"},
	"panelCopyCode": {ID: "panelCopyCode", Zh: "显示这台电脑上面板备份的恢复码（有了它和备份文件就能打开备份里的全部密码）", En: "show the recovery code of the panel backups on this computer (with it and a backup file every stored password can be opened)"},
	"panelCopyStop": {ID: "panelCopyStop", Zh: "停止把面板备份保存到这台电脑（已保存的文件不会删除）", En: "stop keeping panel backups on this computer (files already saved stay)"},
	"drill":         {ID: "drill", Remembered: true, Zh: "在这台电脑上创建和删除用于验证备份的临时虚拟机（只能删除演练创建的虚拟机）", En: "create and delete throwaway virtual machines on this computer to check backups (only machines a drill made can be deleted)"},
}

// askConsent shows the native question; tests replace it.
var askConsent = func(owner uintptr, body, title string) bool {
	const mbTopmost, mbSetForeground = 0x40000, 0x10000
	return messageBox(owner, body, title, mbYesNo|mbIconWarn|mbDefaultNo|mbTopmost|mbSetForeground) == idYes
}

// refusalQuiet is how long a refused ability isn't asked again, so a script
// can't bury the user in dialogs.
const refusalQuiet = time.Minute

type consentKey struct{ panel, capability string }

type consentState struct {
	mu      sync.Mutex
	refused map[consentKey]time.Time
	// asking holds the answer channels of everyone waiting on one question.
	asking map[consentKey][]chan bool
	grants map[consentKey]bool
}

var consents = &consentState{refused: map[consentKey]time.Time{}, asking: map[consentKey][]chan bool{}}

// granted reports whether a panel holds a remembered grant. Gateways ask
// from their own goroutines, so grants are mirrored under consents.mu;
// panel.Grants in the configuration is only written on the UI thread.
func (a *App) granted(panelID, capability string) bool {
	consents.mu.Lock()
	defer consents.mu.Unlock()
	if consents.grants == nil {
		consents.grants = map[consentKey]bool{}
		for _, panel := range a.config.Panels {
			for _, item := range panel.Grants {
				consents.grants[consentKey{panel.ID, item}] = true
			}
		}
	}
	return consents.grants[consentKey{panelID, capability}]
}

// setGrant gives or revokes a remembered grant; UI thread only.
func (a *App) setGrant(panelID, capability string, on bool) bool {
	a.granted(panelID, capability) // load the mirror
	panel := a.config.panel(panelID)
	if panel == nil {
		return false
	}
	kept := []string{}
	had := false
	for _, item := range panel.Grants {
		if item == capability {
			had = true
			continue
		}
		kept = append(kept, item)
	}
	if had == on {
		return false
	}
	if on {
		kept = append(kept, capability)
	}
	sort.Strings(kept)
	panel.Grants = kept
	consents.mu.Lock()
	if on {
		consents.grants[consentKey{panelID, capability}] = true
	} else {
		delete(consents.grants, consentKey{panelID, capability})
	}
	consents.mu.Unlock()
	a.config.save()
	return true
}

// forgetGrants drops a removed panel's grants; UI thread only.
func forgetGrants(panelID string) {
	consents.mu.Lock()
	defer consents.mu.Unlock()
	for key := range consents.grants {
		if key.panel == panelID {
			delete(consents.grants, key)
		}
	}
}

// consent decides a sensitive call from a panel's page. It must run on the
// UI thread (it may show a modal dialog); from elsewhere use consentWait.
// detail says what exactly is asked, such as the port or the address.
func (a *App) consent(panelID, capability, detail string) bool {
	if panelID == "" {
		// The client's own connect screen, served from inside the program.
		return true
	}
	ability, known := capabilities[capability]
	if !known {
		return false
	}
	if ability.Remembered && a.granted(panelID, capability) {
		return true
	}
	key := consentKey{panelID, capability}
	consents.mu.Lock()
	if until, ok := consents.refused[key]; ok && time.Now().Before(until) {
		consents.mu.Unlock()
		logf("bridge: %s for panel %s refused (asked again too soon)", capability, panelID)
		return false
	}
	consents.mu.Unlock()
	name, address := panelID, ""
	if panel := a.config.panel(panelID); panel != nil {
		name, address = panel.Name, panel.URL
		if name == "" {
			name = strings.TrimPrefix(strings.TrimPrefix(address, "https://"), "http://")
		}
	}
	body := fmt.Sprintf(a.t("面板「%s」（%s）请求：\n%s", "The panel \"%s\" (%s) asks to:\n%s"), name, address, a.t(ability.Zh, ability.En))
	if detail = a.consentDetail(capability, detail); detail != "" {
		body += "\n\n" + detail
	}
	if ability.Remembered {
		body += "\n\n" + a.t("允许后这个面板以后不再询问，可以在面板的「名称、图标和地址」里撤销。", "Once allowed, this panel isn't asked again; you can revoke it under the panel's name, picture and addresses.")
	}
	body += "\n\n" + a.t("只有你刚刚在这个面板里做了这件事时才选「是」。", "Choose Yes only if you just did this in that panel.")
	allowed := askConsent(a.ownerFor(panelID), body, a.t("Server Panel 安全确认", "Server Panel security check"))
	logf("bridge: %s for panel %s %s", capability, panelID, map[bool]string{true: "allowed", false: "refused"}[allowed])
	if !allowed {
		consents.mu.Lock()
		consents.refused[key] = time.Now().Add(refusalQuiet)
		consents.mu.Unlock()
		return false
	}
	if ability.Remembered {
		a.setGrant(panelID, capability, true)
	}
	return true
}

// consentDetail is the detail as the question shows it: the import's source
// by its name rather than the word the page sent.
func (a *App) consentDetail(capability, detail string) string {
	if capability != "import" {
		return detail
	}
	switch detail {
	case "ssh":
		return a.t(`来源：本机的 SSH 配置（.ssh\config）`, `Source: this computer's SSH config (.ssh\config)`)
	case "putty":
		return a.t("来源：PuTTY 保存的会话", "Source: the sessions saved in PuTTY")
	case "xshell":
		return a.t("来源：Xshell 的会话文件夹", "Source: Xshell's sessions folder")
	case "xts":
		return a.t("来源：你选择的 Xshell 导出文件", "Source: the Xshell export file you chose")
	}
	return detail
}

// refusedLately is how much longer a panel's page is refused an ability
// without asking, after the user said "No" to it.
func refusedLately(panelID, capability string) time.Duration {
	consents.mu.Lock()
	defer consents.mu.Unlock()
	if until, ok := consents.refused[consentKey{panelID, capability}]; ok {
		if left := time.Until(until); left > 0 {
			return left
		}
	}
	return 0
}

// consentWait asks on the UI thread and waits for the answer; questions
// about the same panel and ability asked meanwhile share one dialog.
func (a *App) consentWait(panelID, capability, detail string) bool {
	if panelID == "" {
		return true
	}
	if ability, ok := capabilities[capability]; ok && ability.Remembered && a.granted(panelID, capability) {
		return true
	}
	key := consentKey{panelID, capability}
	answer := make(chan bool, 1)
	consents.mu.Lock()
	first := len(consents.asking[key]) == 0
	consents.asking[key] = append(consents.asking[key], answer)
	consents.mu.Unlock()
	if first {
		ui(func() {
			allowed := a.consent(panelID, capability, detail)
			consents.mu.Lock()
			waiting := consents.asking[key]
			delete(consents.asking, key)
			consents.mu.Unlock()
			for _, each := range waiting {
				each <- allowed
			}
		})
	}
	select {
	case allowed := <-answer:
		return allowed
	case <-time.After(5 * time.Minute):
		return false
	}
}

// ownerFor is a window of the panel, so the question sits on top of it.
func (a *App) ownerFor(panelID string) uintptr {
	for _, window := range a.order {
		if window.panelID == panelID && window.hwnd != 0 {
			return window.hwnd
		}
	}
	return 0
}

// grantsFor lists a panel's remembered grants for its settings.
func grantsFor(panel Panel) []string {
	if panel.Grants == nil {
		return []string{}
	}
	return panel.Grants
}

// lockRelaxed reports whether new lock settings protect less than the old.
func lockRelaxed(old, next LockSettings) bool {
	if old.Enabled && !next.Enabled {
		return true
	}
	if old.WithWindows && !next.WithWindows {
		return true
	}
	if old.IdleMinutes > 0 && (next.IdleMinutes == 0 || next.IdleMinutes > old.IdleMinutes) {
		return true
	}
	return false
}

// forward finds one of a panel's saved forwards.
func (c *Config) forward(panel, id string) *Forward {
	for index := range c.Forwards {
		if c.Forwards[index].ID == id && c.Forwards[index].Panel == panel {
			return &c.Forwards[index]
		}
	}
	return nil
}

func forwardDetail(item Forward) string {
	host := item.HostName
	if host == "" {
		host = item.HostID
	}
	target := host
	if item.Target != "" {
		target = host + " → " + item.Target
	}
	return fmt.Sprintf("127.0.0.1:%d → %s:%d", item.LocalPort, target, item.Port)
}

// settingCapability is the ability a setting change needs, if any: a new
// proxy can see every panel's traffic, and a weaker lock protects less.
func (a *App) settingCapability(key string, value any) string {
	switch key {
	case "proxy":
		if text, ok := value.(string); ok && strings.TrimSpace(text) != a.config.Proxy {
			return "proxy"
		}
	case "lock":
		raw, _ := json.Marshal(value)
		var next LockSettings
		if json.Unmarshal(raw, &next) == nil && lockRelaxed(a.config.Lock, next) {
			return "lock"
		}
	}
	return ""
}

func settingDetail(key string, value any) string {
	if key == "proxy" {
		if text, ok := value.(string); ok {
			if strings.TrimSpace(text) == "" {
				return "→ direct"
			}
			return "→ " + strings.TrimSpace(text)
		}
	}
	return ""
}
