//go:build windows

package main

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	exeName      = "ServerPanel.exe"
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\ServerPanel`
	runKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue     = "ServerPanel"
	protocolKey  = `Software\Classes\serverpanel`
	shortcutName = "Server Panel.lnk"
	linkScheme   = "serverpanel://"
)

func installDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "ServerPanel")
}

func installedExe() string { return filepath.Join(installDir(), exeName) }

// installIfNeeded makes a downloaded exe installed, for this user and without
// administrator rights, then hands over to the installed copy. It returns true
// when this process should leave.
func installIfNeeded(args []string, mutex windows.Handle, quiet bool) bool {
	current, err := os.Executable()
	if err != nil {
		return false
	}
	if strings.EqualFold(filepath.Clean(current), filepath.Clean(installedExe())) {
		registerProtocol(current)
		// Updates replace the program without going through the install.
		noteInstalledVersion()
		return false
	}
	// Only the first time: running a newer download over an install just updates it.
	if _, err := os.Stat(installedExe()); err != nil && !quiet {
		lang := loadConfig().Lang
		switch messageBox(0, fmt.Sprintf(text(lang, "把 Server Panel 安装到这台电脑吗？\n\n位置：%s\n会创建开始菜单和桌面快捷方式，不需要管理员权限，可以在 Windows 设置里卸载。\n\n选「否」只运行这一次，不安装。", "Install Server Panel on this computer?\n\nLocation: %s\nIt adds Start menu and desktop shortcuts, needs no administrator rights, and can be uninstalled from Windows Settings.\n\nChoose No to just run it this once."), installDir()), "Server Panel", mbYesNoCancel|mbIconInfo) {
		case idNo:
			return false
		case idCancel:
			return true
		}
	}
	if err := os.MkdirAll(installDir(), 0o755); err != nil {
		logf("install: %v", err)
		return false
	}
	if err := copyFile(current, installedExe()); err != nil {
		// The installed copy may be running an older version: move it aside.
		_ = os.Rename(installedExe(), installedExe()+".old")
		if err := copyFile(current, installedExe()); err != nil {
			logf("install copy: %v", err)
			return false
		}
	}
	// The offline package has the QEMU pack beside the program: it goes along,
	// so the lab sets up QEMU without downloading it.
	pack := filepath.Join(filepath.Dir(current), qemuPackName)
	if _, err := os.Stat(pack); err == nil {
		if err := copyFile(pack, filepath.Join(installDir(), qemuPackName)); err != nil {
			logf("install QEMU pack: %v", err)
		}
	}
	writeInstallEntries()
	// The installed copy must find the single-instance mutex free, or it would
	// take this process for a running client and leave without a window.
	_ = windows.CloseHandle(mutex)
	if dataDirVal != "" {
		args = append([]string{"--data-dir=" + dataDirVal}, args...)
	}
	if err := exec.Command(installedExe(), args...).Start(); err != nil {
		logf("start installed copy: %v", err)
		return false
	}
	return true
}

func copyFile(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

func startMenuShortcut() string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`, shortcutName)
}

func desktopShortcut() string {
	folder, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return ""
	}
	return filepath.Join(folder, shortcutName)
}

func writeInstallEntries() {
	exe := installedExe()
	createShortcut(startMenuShortcut(), exe)
	if path := desktopShortcut(); path != "" {
		createShortcut(path, exe)
	}
	registerProtocol(exe)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		logf("uninstall entry: %v", err)
		return
	}
	defer key.Close()
	_ = key.SetStringValue("DisplayName", "Server Panel")
	setInstalledVersion(key, exe)
	_ = key.SetStringValue("Publisher", "Server Panel")
	_ = key.SetStringValue("DisplayIcon", exe)
	_ = key.SetStringValue("InstallLocation", installDir())
	_ = key.SetStringValue("UninstallString", fmt.Sprintf(`"%s" --uninstall`, exe))
	_ = key.SetStringValue("QuietUninstallString", fmt.Sprintf(`"%s" --uninstall --quiet`, exe))
	_ = key.SetDWordValue("NoModify", 1)
	_ = key.SetDWordValue("NoRepair", 1)
}

func setInstalledVersion(key registry.Key, exe string) {
	_ = key.SetStringValue("DisplayVersion", Version)
	if info, err := os.Stat(exe); err == nil {
		_ = key.SetDWordValue("EstimatedSize", uint32(info.Size()/1024))
	}
}

func noteInstalledVersion() {
	key, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	setInstalledVersion(key, installedExe())
}

func registerProtocol(exe string) {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, protocolKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	_ = key.SetStringValue("", "URL:Server Panel")
	_ = key.SetStringValue("URL Protocol", "")
	command, _, err := registry.CreateKey(registry.CURRENT_USER, protocolKey+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer command.Close()
	_ = command.SetStringValue("", fmt.Sprintf(`"%s" "%%1"`, exe))
}

// createShortcut writes a .lnk through the shell's own COM objects.
func createShortcut(path, target string) {
	clsidShellLink := windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLink := windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile := windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	var link uintptr
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, uintptr(unsafe.Pointer(&iidShellLink)), uintptr(unsafe.Pointer(&link))); int32(hr) < 0 || link == 0 {
		logf("shortcut: CoCreateInstance %x", hr)
		return
	}
	defer comCall(link, 2)
	comCall(link, 20, up(target))              // SetPath
	comCall(link, 9, up(filepath.Dir(target))) // SetWorkingDirectory
	comCall(link, 17, up(target), 0)           // SetIconLocation
	comCall(link, 7, up("Server Panel"))       // SetDescription
	var persist uintptr
	if hr := comCall(link, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&persist))); int32(hr) < 0 || persist == 0 {
		return
	}
	defer comCall(persist, 2)
	comCall(persist, 6, up(path), 1) // Save
}

func autostartEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	_, _, err = key.GetStringValue(runValue)
	return err == nil
}

func setAutostart(on bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !on {
		if err := key.DeleteValue(runValue); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return key.SetStringValue(runValue, fmt.Sprintf(`"%s" --background`, exe))
}

func runUninstall(quiet bool) {
	lang := loadConfig().Lang
	removeData := false
	if !quiet {
		if messageBox(0, text(lang, "要卸载 Server Panel 客户端吗？服务器和面板上的数据不受影响。", "Uninstall the Server Panel client? Nothing on your servers or panels is affected."), "Server Panel", mbYesNo|mbIconWarn) != idYes {
			return
		}
		removeData = messageBox(0, text(lang, "同时删除这台电脑上的客户端设置和登录状态吗？", "Also remove the client's settings and sign-ins from this computer?"), "Server Panel", mbYesNo|mbIconInfo) == idYes
	}
	// A client still running would keep its files, and its tray icon, in place.
	closeRunning()
	_ = os.Remove(startMenuShortcut())
	if path := desktopShortcut(); path != "" {
		_ = os.Remove(path)
	}
	_ = setAutostart(false)
	_ = registry.DeleteKey(registry.CURRENT_USER, protocolKey+`\shell\open\command`)
	_ = registry.DeleteKey(registry.CURRENT_USER, protocolKey+`\shell\open`)
	_ = registry.DeleteKey(registry.CURRENT_USER, protocolKey+`\shell`)
	_ = registry.DeleteKey(registry.CURRENT_USER, protocolKey)
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey)
	// A running exe cannot delete itself, so a detached cmd does it a moment later.
	script := fmt.Sprintf(`ping -n 3 127.0.0.1 >nul & rmdir /s /q "%s"`, installDir())
	if removeData {
		script += fmt.Sprintf(` & rmdir /s /q "%s"`, dataDir())
	}
	command := exec.Command("cmd.exe")
	command.SysProcAttr = hiddenProcess()
	// cmd has its own quoting: Go's escaping of an argument would break the paths.
	command.SysProcAttr.CmdLine = `cmd.exe /c "` + script + `"`
	_ = command.Start()
}

// ---- deep links ----

func deepLinkFrom(args []string) string {
	for _, arg := range args {
		if strings.HasPrefix(strings.ToLower(arg), linkScheme) {
			return arg
		}
	}
	return ""
}

// parseDeepLink reads serverpanel://open?panel=<origin>&path=<path>.
func parseDeepLink(link string) (origin, path string, ok bool) {
	parsed, err := url.Parse(link)
	if err != nil || !strings.EqualFold(parsed.Scheme, "serverpanel") || parsed.Host != "open" {
		return "", "", false
	}
	path = parsed.Query().Get("path")
	if path == "" {
		path = "/"
	}
	if !validPanelPath(path) {
		return "", "", false
	}
	if raw := parsed.Query().Get("panel"); raw != "" {
		normalized, err := normalizePanelURL(raw)
		if err != nil {
			return "", "", false
		}
		origin = normalized
	}
	return origin, path, true
}
