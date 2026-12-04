//go:build windows

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// The startup self-check names what keeps the client from opening, in words
// a user can act on, instead of a blank window or a program that quits
// without a word. It runs when the page view or the local gateway cannot
// start, and on demand with --self-check; either way it also writes a
// diagnostics file to the desktop to hand to whoever helps.

// startupFinding is one thing the self-check looked at.
type startupFinding struct {
	Name string // short English key, also the line's start in the report
	OK   bool
	ZH   string
	EN   string
}

func (f startupFinding) text(lang string) string { return text(lang, f.ZH, f.EN) }

// lowDiskBytes is where free space on the data folder's drive is too little
// for the page view's profile to start.
const lowDiskBytes = 300 << 20

// startupCheck looks at everything that has kept the client from opening on
// someone's computer so far.
func startupCheck() []startupFinding {
	return []startupFinding{
		checkWebView2(),
		checkWritable("data", dataDir()),
		checkWritable("webview", filepath.Join(dataDir(), "webview")),
		checkLoopback(),
		checkDiskSpace(dataDir()),
		checkLastCrash(filepath.Join(dataDir(), "crash.log"), filepath.Join(dataDir(), "crash.seen")),
	}
}

func checkWebView2() startupFinding {
	version, _ := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	switch {
	case version != "":
		return startupFinding{Name: "webview2", OK: true, ZH: "WebView2 运行时 " + version, EN: "WebView2 runtime " + version}
	case webviewloader.HasMismatchedArchWebView2():
		return startupFinding{Name: "webview2", ZH: "只装了和 64 位客户端不匹配的 WebView2（例如 32 位），需要装 64 位版本", EN: "Only a WebView2 that doesn't match the 64-bit client is installed (for example 32-bit); the 64-bit one is needed"}
	}
	return startupFinding{Name: "webview2", ZH: "没有装 Microsoft Edge WebView2 运行时", EN: "The Microsoft Edge WebView2 runtime is not installed"}
}

// checkWritable creates and removes a file in folder: a folder the user may
// not write to, or one an antivirus program holds, stops the page view.
func checkWritable(name, folder string) startupFinding {
	finding := startupFinding{Name: name}
	label := map[string][2]string{"data": {"数据目录", "The data folder"}, "webview": {"页面组件的数据目录", "The page view's data folder"}}[name]
	if err := os.MkdirAll(folder, 0o700); err != nil {
		finding.ZH, finding.EN = fmt.Sprintf("%s无法创建：%s（%v）", label[0], folder, err), fmt.Sprintf("%s cannot be created: %s (%v)", label[1], folder, err)
		return finding
	}
	probe := filepath.Join(folder, ".sp-selfcheck-"+strconv.Itoa(os.Getpid()))
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		finding.ZH, finding.EN = fmt.Sprintf("%s不能写入：%s（%v）。可能是权限不够，或被杀毒软件拦截", label[0], folder, err), fmt.Sprintf("%s cannot be written: %s (%v). The account may lack permission, or an antivirus program may be blocking it", label[1], folder, err)
		return finding
	}
	_ = os.Remove(probe)
	finding.OK = true
	finding.ZH, finding.EN = label[0]+"可以写入", label[1]+" can be written"
	return finding
}

// checkLoopback opens a port on 127.0.0.1 and connects to it: the page talks
// to the panel through such a port, and a firewall or antivirus program that
// blocks it leaves the window blank.
func checkLoopback() startupFinding {
	finding := startupFinding{Name: "loopback"}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		finding.ZH, finding.EN = "不能在本机 127.0.0.1 上开端口（"+err.Error()+"）。可能是防火墙或杀毒软件拦截", "Cannot open a port on 127.0.0.1 ("+err.Error()+"). A firewall or antivirus program may be blocking it"
		return finding
	}
	defer listener.Close()
	accepted := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			conn.Close()
		}
		accepted <- err
	}()
	conn, err := net.DialTimeout("tcp", listener.Addr().String(), 3*time.Second)
	if err == nil {
		conn.Close()
		select {
		case err = <-accepted:
		case <-time.After(3 * time.Second):
			err = fmt.Errorf("no answer")
		}
	}
	if err != nil {
		finding.ZH, finding.EN = "本机 127.0.0.1 的端口连不上（"+err.Error()+"）。可能是防火墙或杀毒软件拦截", "A port on 127.0.0.1 cannot be reached ("+err.Error()+"). A firewall or antivirus program may be blocking it"
		return finding
	}
	finding.OK = true
	finding.ZH, finding.EN = "本机端口可以连接", "Local ports can be reached"
	return finding
}

func checkDiskSpace(folder string) startupFinding {
	finding := startupFinding{Name: "disk", OK: true}
	path, err := windows.UTF16PtrFromString(filepath.VolumeName(folder) + `\`)
	if err != nil {
		return finding
	}
	var free, total, totalFree uint64
	if windows.GetDiskFreeSpaceEx(path, &free, &total, &totalFree) != nil {
		finding.ZH, finding.EN = "无法读取磁盘剩余空间", "Free disk space could not be read"
		return finding
	}
	return diskFinding(free)
}

func diskFinding(free uint64) startupFinding {
	finding := startupFinding{Name: "disk", OK: free >= lowDiskBytes}
	size := fmt.Sprintf("%.0f MB", float64(free)/(1<<20))
	if finding.OK {
		finding.ZH, finding.EN = "数据目录所在磁盘剩余 "+size, size+" free on the data folder's drive"
	} else {
		finding.ZH, finding.EN = "数据目录所在磁盘只剩 "+size+"，页面组件可能启动不了，请先清理磁盘", "Only "+size+" free on the data folder's drive; the page view may not start until some space is freed"
	}
	return finding
}

// checkLastCrash says whether the client crashed since the last check: Go
// appends a crash's trace to crash.log, and crash.seen keeps the size the
// log had when it was last looked at.
func checkLastCrash(logPath, seenPath string) startupFinding {
	finding := startupFinding{Name: "crash", OK: true, ZH: "上次运行没有崩溃记录", EN: "No crash since the last start"}
	info, err := os.Stat(logPath)
	if err != nil {
		return finding
	}
	seen := int64(0)
	if raw, err := os.ReadFile(seenPath); err == nil {
		seen, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	}
	_ = os.WriteFile(seenPath, []byte(strconv.FormatInt(info.Size(), 10)), 0o600)
	if seen > info.Size() {
		seen = 0 // the log was moved aside and started again
	}
	if info.Size() <= seen {
		return finding
	}
	raw, err := os.ReadFile(logPath)
	if err != nil || int64(len(raw)) <= seen {
		return finding
	}
	reason := crashReason(string(raw[seen:]))
	if reason == "" {
		return finding
	}
	when := info.ModTime().Format("2006-01-02 15:04")
	finding.OK = false
	finding.ZH, finding.EN = "上次运行在 "+when+" 崩溃："+reason, "The last run crashed at "+when+": "+reason
	return finding
}

// crashReason is the first line of a Go crash trace that says what happened.
func crashReason(trace string) string {
	for _, line := range strings.Split(trace, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "panic:") || strings.HasPrefix(line, "fatal error:") || strings.HasPrefix(line, "Exception ") {
			return clipHead(line, 200)
		}
	}
	return ""
}

// selfCheckReport is the findings as the user reads them, problems first.
func selfCheckReport(lang string, findings []startupFinding) string {
	var problems, fine []string
	for _, finding := range findings {
		if finding.OK {
			fine = append(fine, "✓ "+finding.text(lang))
		} else {
			problems = append(problems, "✗ "+finding.text(lang))
		}
	}
	var out strings.Builder
	if len(problems) == 0 {
		out.WriteString(text(lang, "自检没有发现问题。", "The self-check found no problem."))
	} else {
		out.WriteString(text(lang, "自检发现以下问题：", "The self-check found:"))
		out.WriteString("\n" + strings.Join(problems, "\n"))
	}
	if len(fine) > 0 {
		out.WriteString("\n\n" + strings.Join(fine, "\n"))
	}
	return out.String()
}

// startupProblems says whether any finding is a problem.
func startupProblems(findings []startupFinding) bool {
	for _, finding := range findings {
		if !finding.OK {
			return true
		}
	}
	return false
}

// selfCheckSummary is the report in English for the diagnostics file, with
// the facts a helper asks for first.
func selfCheckSummary(findings []startupFinding) string {
	webview, _ := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	var out strings.Builder
	fmt.Fprintf(&out, "Server Panel %s (build %s)\nWindows %s, %s\nWebView2 %s\nCreated %s\n\nStartup self-check\n", displayVersion(), Version, windowsVersion(), runtime.GOARCH, webview, time.Now().Format(time.RFC3339))
	for _, finding := range findings {
		mark := "ok  "
		if !finding.OK {
			mark = "FAIL"
		}
		fmt.Fprintf(&out, "%s %-8s %s\n", mark, finding.Name, finding.EN)
	}
	return out.String()
}

// writeStartupDiagnostics writes the diagnostics file to the desktop (or the
// data folder when there is no desktop) and returns where it went.
func writeStartupDiagnostics(findings []startupFinding) (string, error) {
	folder, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil || folder == "" {
		folder = dataDir()
	}
	dest := filepath.Join(folder, diagnosticsFileName(time.Now()))
	if err := writeDiagnostics(dest, selfCheckSummary(findings), map[string]string{}); err != nil {
		return "", err
	}
	return dest, nil
}

// startupCauseText runs the self-check, saves the diagnostics file and
// returns what to tell the user (the problems found and where the file is)
// and whether it found a problem.
func startupCauseText(lang string) (string, bool) {
	findings := startupCheck()
	for _, finding := range findings {
		if !finding.OK {
			logf("self-check: %s: %s", finding.Name, finding.EN)
		}
	}
	report := selfCheckReport(lang, findings)
	if dest, err := writeStartupDiagnostics(findings); err == nil {
		report += "\n\n" + text(lang, "诊断文件已保存到：", "A diagnostics file was saved to: ") + dest + "\n" + text(lang, "需要帮助时把它发给技术支持，里面没有密码和服务器地址。", "Send it to whoever helps you; it holds no passwords or server addresses.")
	} else {
		logf("self-check: diagnostics: %v", err)
	}
	return report, startupProblems(findings)
}

// runSelfCheck is --self-check: it shows the report and exits 1 when it
// found a problem, so a support script can run it too.
func runSelfCheck(lang string, quiet bool) int {
	report, problems := startupCauseText(lang)
	logf("self-check run:\n%s", report)
	if !quiet {
		icon := uint32(mbIconInfo)
		if problems {
			icon = mbIconWarn
		}
		messageBox(0, report, text(lang, "Server Panel 自检", "Server Panel self-check"), mbOK|icon)
	}
	if problems {
		return 1
	}
	return 0
}

// gatewayFailed tells the user once why a window stays empty: the local
// gateway the page talks through would not start. Before, only the log said so.
func (a *App) gatewayFailed(w *Window, err error) {
	if a.gatewayCause || a.quitting || w == nil || w.closing {
		return
	}
	a.gatewayCause = true
	cause, _ := startupCauseText(a.config.Lang)
	messageBox(w.hwnd, a.t("客户端的本机连接组件没有启动（"+err.Error()+"），窗口暂时是空的。\n\n"+cause, "The client's local connection did not start ("+err.Error()+"), so the window is empty for now.\n\n"+cause), "Server Panel", mbOK|mbIconWarn)
}

// noticeLastCrash says in the tray when the last run crashed, so a client
// that "just closed" by itself is not a mystery; the trace is in crash.log
// and in any diagnostics file.
func (a *App) noticeLastCrash() {
	go func() {
		finding := checkLastCrash(filepath.Join(dataDir(), "crash.log"), filepath.Join(dataDir(), "crash.seen"))
		if finding.OK {
			return
		}
		logf("self-check: %s", finding.EN)
		ui(func() {
			a.tray.balloon(a.t("客户端上次异常退出", "The client closed unexpectedly last time"), a.t(finding.ZH+"。在设置里导出诊断文件可以把原因发给技术支持。", finding.EN+". Export a diagnostics file in Settings to send the cause to support."), niifWarning)
		})
	}()
}
