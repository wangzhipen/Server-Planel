//go:build windows

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"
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

type installOptions struct {
	Dir               string
	DataDir           string
	DesktopShortcut   bool
	StartMenuShortcut bool
	Autostart         bool
}

var customInstallDir string

func defaultInstallDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "ServerPanel")
}

func recordedInstallDir() string {
	return readUninstallString("InstallLocation")
}

func recordedDataDir() string {
	return readUninstallString("DataLocation")
}

func readUninstallString(name string) string {
	key, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	dir, _, err := key.GetStringValue(name)
	if err != nil {
		return ""
	}
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Clean(dir)
}

// findBundledWebView2Installer looks for an offline Microsoft Edge WebView2
// installer placed beside ServerPanel.exe (for air-gapped / intranet deployments).
func findBundledWebView2Installer(dir string) string {
	if dir == "" {
		return ""
	}
	for _, name := range []string{
		"MicrosoftEdgeWebView2RuntimeInstallerX64.exe",
		"MicrosoftEdgeWebview2Setup.exe",
		"WebView2Setup.exe",
	} {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
			return candidate
		}
	}
	return ""
}

func installDir() string {
	if customInstallDir != "" {
		return customInstallDir
	}
	if recorded := recordedInstallDir(); recorded != "" {
		return recorded
	}
	return defaultInstallDir()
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
	opts := installOptions{
		Dir:               installDir(),
		DesktopShortcut:   true,
		StartMenuShortcut: true,
		Autostart:         false,
	}
	if _, err := os.Stat(installedExe()); err != nil && !quiet {
		res := runInstallWizard(current, loadConfig().Lang)
		switch res.action {
		case wizardRunOnce:
			return false
		case wizardCancel, wizardInstalledExit:
			return true
		case wizardInstalledLaunch:
			customInstallDir = res.opts.Dir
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
	}
	if err := installFilesWithOptions(current, opts); err != nil {
		logf("install: %v", err)
		return false
	}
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

// installFiles copies the program (and the QEMU pack beside it) into the
// install folder and writes the shortcuts and the uninstall entry.
func installFiles(current string) error {
	return installFilesWithOptions(current, installOptions{
		Dir:               installDir(),
		DesktopShortcut:   true,
		StartMenuShortcut: true,
	})
}

func installFilesWithOptions(current string, opts installOptions) error {
	targetDir := strings.TrimSpace(opts.Dir)
	if targetDir == "" {
		targetDir = installDir()
	}
	targetDir = filepath.Clean(targetDir)
	customInstallDir = targetDir
	targetExe := filepath.Join(targetDir, exeName)

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Clean(current), filepath.Clean(targetExe)) {
		if err := copyFile(current, targetExe); err != nil {
			// The installed copy may be running an older version: move it aside.
			_ = os.Rename(targetExe, targetExe+".old")
			if err := copyFile(current, targetExe); err != nil {
				return fmt.Errorf("copy: %w", err)
			}
		}
	}
	// The offline package has the QEMU pack beside the program: it goes along,
	// so the lab sets up QEMU without downloading it.
	pack := filepath.Join(filepath.Dir(current), qemuPackName)
	if _, err := os.Stat(pack); err == nil && !strings.EqualFold(filepath.Dir(current), targetDir) {
		if err := copyFile(pack, filepath.Join(targetDir, qemuPackName)); err != nil {
			logf("install QEMU pack: %v", err)
		}
	}
	// If an offline WebView2 installer is bundled beside the exe, carry it over too.
	if wv := findBundledWebView2Installer(filepath.Dir(current)); wv != "" && !strings.EqualFold(filepath.Dir(current), targetDir) {
		if err := copyFile(wv, filepath.Join(targetDir, filepath.Base(wv))); err != nil {
			logf("install bundled WebView2: %v", err)
		}
	}
	if d := strings.TrimSpace(opts.DataDir); d != "" && filepath.IsAbs(d) {
		dataDirVal = filepath.Clean(d)
		_ = os.MkdirAll(dataDirVal, 0o700)
	}
	writeInstallEntriesWithOptions(opts)
	if opts.Autostart {
		if key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
			_ = setAutostartFor(key, targetExe)
			key.Close()
		}
	}
	return nil
}

// runInstallOnly is `ServerPanel.exe --install [--quiet] [--autostart]`, for
// software deployment tools: it installs for the current user and leaves
// without starting the client. The exit code says whether it worked.
func runInstallOnly(quiet, autostart bool) int {
	current, err := os.Executable()
	if err == nil {
		err = installFiles(current)
	}
	if err == nil {
		registerProtocol(installedExe())
		if autostart {
			var key registry.Key
			if key, _, err = registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
				err = setAutostartFor(key, installedExe())
				key.Close()
			}
		}
	}
	if err != nil {
		logf("install: %v", err)
		if !quiet {
			messageBox(0, text(loadConfig().Lang, "安装失败："+err.Error(), "Install failed: "+err.Error()), "Server Panel", mbOK|mbIconWarn)
		}
		return 1
	}
	if !quiet {
		messageBox(0, text(loadConfig().Lang, "Server Panel 已安装到 "+installDir(), "Server Panel is installed in "+installDir()), "Server Panel", mbOK|mbIconInfo)
	}
	return 0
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
	writeInstallEntriesWithOptions(installOptions{
		Dir:               installDir(),
		DesktopShortcut:   true,
		StartMenuShortcut: true,
	})
}

func writeInstallEntriesWithOptions(opts installOptions) {
	exe := installedExe()
	if opts.StartMenuShortcut {
		createShortcut(startMenuShortcut(), exe)
	}
	if opts.DesktopShortcut {
		if path := desktopShortcut(); path != "" {
			createShortcut(path, exe)
		}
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
	if d := strings.TrimSpace(opts.DataDir); d != "" && filepath.IsAbs(d) {
		_ = key.SetStringValue("DataLocation", filepath.Clean(d))
	} else if dataDirVal != "" && filepath.IsAbs(dataDirVal) {
		_ = key.SetStringValue("DataLocation", filepath.Clean(dataDirVal))
	}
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
	return setAutostartFor(key, exe)
}

func setAutostartFor(key registry.Key, exe string) error {
	return key.SetStringValue(runValue, fmt.Sprintf(`"%s" --background`, exe))
}

// labLeftovers is what the lab keeps on this computer: its machines and the
// folders that hold machines, images and templates (in the data folder, or
// where the lab was moved to).
func labLeftovers(lab *Lab) (machines []labVM, folders []string) {
	machines = lab.machines()
	storage := lab.storage()
	for _, part := range labStorageParts {
		folder := filepath.Join(storage, part)
		if entries, err := os.ReadDir(folder); err == nil && len(entries) > 0 {
			folders = append(folders, folder)
		}
	}
	return machines, folders
}

// labRemovalPaths: the lab's own folders, never the folder it was moved to
// (that can be a whole drive the user also uses for other things).
func labRemovalPaths(lab *Lab) []string {
	paths := []string{}
	for _, part := range labStorageParts {
		paths = append(paths, filepath.Join(lab.storage(), part))
	}
	return append(paths, lab.root, labQEMUDir())
}

// uninstallPaths lists what an uninstall deletes. Settings without the lab
// clear the data folder except the lab's folders (vmlab, qemu, and wherever
// the machines are kept), so a reinstall finds the machines again.
func uninstallPaths(install, data string, removeData, removeLab bool, storage string, labPaths []string) []string {
	paths := []string{install}
	switch {
	case removeData && removeLab:
		paths = append(paths, data)
	case removeData:
		entries, _ := os.ReadDir(data)
		for _, entry := range entries {
			path := filepath.Join(data, entry.Name())
			if strings.EqualFold(entry.Name(), "vmlab") || strings.EqualFold(entry.Name(), "qemu") || within(path, storage) {
				continue
			}
			paths = append(paths, path)
		}
	}
	if removeLab {
		for _, path := range labPaths {
			if !within(data, path) || !removeData {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

func runUninstall(quiet, removeLabQuietly bool) {
	lang := loadConfig().Lang
	removeData := false
	removeLab := quiet && removeLabQuietly
	// Both folders are read from the uninstall entry, which is deleted below:
	// read them first, or a client installed with --dir would be looked for
	// in the default folder and left on disk.
	install, data := installDir(), dataDir()
	lab := newLab(filepath.Join(data, "vmlab"))
	machines, labFolders := labLeftovers(lab)
	if !quiet {
		if messageBox(0, text(lang, "要卸载 Server Panel 客户端吗？服务器和面板上的数据不受影响。", "Uninstall the Server Panel client? Nothing on your servers or panels is affected."), "Server Panel", mbYesNo|mbIconWarn) != idYes {
			return
		}
		removeData = messageBox(0, text(lang, "同时删除这台电脑上的客户端设置和登录状态吗？", "Also remove the client's settings and sign-ins from this computer?"), "Server Panel", mbYesNo|mbIconInfo) == idYes
		// The lab is asked about on its own, and kept unless the user says
		// otherwise: machines can hold work that exists nowhere else.
		if len(machines) > 0 || len(labFolders) > 0 {
			removeLab = messageBox(0, fmt.Sprintf(text(lang, "虚拟机实验室里有 %d 台虚拟机，数据在：\n%s\n\n选「否」保留它们，重新安装客户端后可以继续使用。\n选「是」会关闭并永久删除这些虚拟机、镜像和模板，无法恢复。\n\n要删除虚拟机数据吗？", "The virtual machine lab has %d machines, kept in:\n%s\n\nChoose No to keep them; reinstalling the client picks them up again.\nChoose Yes to stop and permanently delete these machines, images and templates. This cannot be undone.\n\nDelete the virtual machine data?"), len(machines), lab.storage()), "Server Panel", mbYesNo|mbIconWarn|mbDefaultNo) == idYes
		}
	}
	// A client still running would keep its files, and its tray icon, in place.
	closeRunning()
	if removeLab {
		// Running machines hold their disks open.
		for _, vm := range machines {
			if lab.running(vm) {
				if err := lab.kill(vm); err != nil {
					logf("uninstall: stop %s: %v", vm.Name, err)
				}
			}
		}
	}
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
	// A running exe cannot delete itself, so a detached PowerShell process removes
	// the literal paths after exit without cmd.exe shell interpolation.
	paths := uninstallPaths(install, data, removeData, removeLab, lab.storage(), labRemovalPaths(lab))
	if encoded, err := encodeUninstallCommand(paths, os.Getpid()); err == nil {
		command := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encoded)
		command.SysProcAttr = hiddenProcess()
		_ = command.Start()
	}
}

func encodePSCommand(ps string) string {
	u16 := utf16.Encode([]rune(ps))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// encodeUninstallCommand removes the paths once this process has exited.
// A file can stay locked for a moment after its process ends (a virus
// scanner, a WebView2 helper still shutting down), so each path is tried
// again for up to 30 seconds instead of once.
func encodeUninstallCommand(paths []string, pid int) (string, error) {
	raw, err := json.Marshal(paths)
	if err != nil {
		return "", err
	}
	b64 := base64.StdEncoding.EncodeToString(raw)
	ps := fmt.Sprintf(
		"Wait-Process -Id %d -Timeout 30 -ErrorAction SilentlyContinue; Start-Sleep -Seconds 1; "+
			"$items = [System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('%s')) | ConvertFrom-Json; "+
			"foreach ($try in 1..30) { $left = $false; foreach ($p in $items) { if ($p -and (Test-Path -LiteralPath $p)) { Remove-Item -LiteralPath $p -Recurse -Force -ErrorAction SilentlyContinue; if (Test-Path -LiteralPath $p) { $left = $true } } }; if (-not $left) { break }; Start-Sleep -Seconds 1 }",
		pid, b64,
	)
	return encodePSCommand(ps), nil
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
