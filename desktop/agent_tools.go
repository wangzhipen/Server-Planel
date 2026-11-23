package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Client-executed tools (plan CA2): the panel's AI asks the client to do
// one thing on this computer. Each call is confirmed in a native message box
// naming the panel and what will happen; there is no general command
// execution. The result goes back only to the window (and so the panel)
// that asked.

const (
	clientTextLimit    = 20000
	clientFileLimit    = 256 << 10
	clientImageMaxSide = 1600
	clientImageBytes   = 2500 << 10
)

var (
	clientToolToken = regexp.MustCompile(`^ct_[0-9a-f]{32}$`)
	clientHostName  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	// Proxies in TUN or fake-IP mode (Clash and the like) answer DNS with
	// addresses from this range and accept every TCP connection themselves.
	fakeIPRange = &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}

	procGetOpenFileNameW          = comdlg32.NewProc("GetOpenFileNameW")
	procGetClipboardSequenceNum   = user32.NewProc("GetClipboardSequenceNumber")
	procIsClipboardFormatAvailble = user32.NewProc("IsClipboardFormatAvailable")
)

// clientToolRunners are the tools the program runs; local_open is the
// page's own. Tests replace them.
var clientToolRunners = map[string]func(ctx context.Context, w *Window, args map[string]any) (content, picture string, err error){
	"local_net_check": func(ctx context.Context, _ *Window, args map[string]any) (string, string, error) {
		content, err := netCheck(ctx, args)
		return content, "", err
	},
	"local_clipboard_read": func(context.Context, *Window, map[string]any) (string, string, error) {
		content, err := readClipboardText()
		return content, "", err
	},
	"local_file_attach": func(_ context.Context, w *Window, args map[string]any) (string, string, error) {
		content, err := w.attachFile(args)
		return content, "", err
	},
	"local_screenshot": func(ctx context.Context, _ *Window, _ map[string]any) (string, string, error) {
		picture, err := captureSnip(ctx)
		return "", picture, err
	},
}

var (
	clientToolTimeout = 2 * time.Minute
	// emitClientResult answers on the UI thread, to the asking window only.
	emitClientResult = func(w *Window, result map[string]any) { ui(func() { w.emit(result) }) }
)

// clientToolDetail is what the native confirmation shows for one call, or
// false when the call is not one the client runs.
func (a *App) clientToolDetail(tool string, args map[string]any) (string, bool) {
	reason := clientArgText(args, "reason", 160)
	with := func(zh, en string) string {
		text := a.t(zh, en)
		if reason != "" {
			text += "\n" + a.t("AI 给出的原因：", "The AI's reason: ") + reason
		}
		return text
	}
	switch tool {
	case "local_net_check":
		target, ports, err := netCheckTarget(args)
		if err != nil {
			return "", false
		}
		trace := ""
		if args["trace"] == true {
			trace = a.t("，并追踪路由", ", and trace the route")
		}
		return fmt.Sprintf(a.t("从这台电脑检查到 %s 的网络：解析域名，连接端口 %s%s。", "Check the network from this computer to %s: resolve the name and connect to ports %s%s."), target, joinPorts(ports), trace), true
	case "local_clipboard_read":
		return a.t("读取剪贴板里的文字，交给面板的 AI。", "Read the text on the clipboard and give it to the panel's AI."), true
	case "local_file_attach":
		return with("打开文件选择框，由你选一个文本文件交给面板的 AI（不超过 256 KB）。", "Open a file picker; you choose one text file to give to the panel's AI (up to 256 KB)."), true
	case "local_screenshot":
		return with("打开 Windows 截图工具，由你框选一块区域，把截图交给面板的 AI。截图也会留在剪贴板里。", "Open the Windows snipping tool; you select an area and the snip goes to the panel's AI. The snip also stays on the clipboard."), true
	}
	return "", false
}

// runClientTool asks, runs and answers one call. It runs off the UI thread.
func (w *Window) runClientTool(id, tool string, args map[string]any) {
	a := w.app
	answer := func(result map[string]any) {
		result["t"], result["id"] = "clientToolResult", id
		emitClientResult(w, result)
	}
	run, known := clientToolRunners[tool]
	if w.panel == nil || !known {
		answer(map[string]any{"ok": false, "error": "unavailable"})
		return
	}
	detail, ok := a.clientToolDetail(tool, args)
	if !ok {
		answer(map[string]any{"ok": false, "error": "unavailable"})
		return
	}
	// Every call is its own question: two calls never share one answer.
	asked := make(chan bool, 1)
	panelID := w.panelID
	ui(func() { asked <- a.consent(panelID, "agent", detail) })
	if !<-asked {
		answer(map[string]any{"ok": false, "error": "refused"})
		return
	}
	logf("client tool %s for panel %s", tool, panelID)
	ctx, cancel := context.WithTimeout(context.Background(), clientToolTimeout)
	defer cancel()
	type outcome struct {
		content, picture string
		err              error
	}
	done := make(chan outcome, 1)
	go func() {
		content, picture, err := run(ctx, w, args)
		done <- outcome{content, picture, err}
	}()
	var ran outcome
	select {
	case ran = <-done:
	case <-ctx.Done():
	}
	content, picture, err := ran.content, ran.picture, ran.err
	if ctx.Err() != nil {
		answer(map[string]any{"ok": false, "error": "timeout"})
		return
	}
	if errors.Is(err, errClientCancelled) {
		answer(map[string]any{"ok": false, "error": "refused"})
		return
	}
	if err != nil {
		answer(map[string]any{"ok": false, "error": truncateText(err.Error(), 200)})
		return
	}
	result := map[string]any{"ok": true, "content": content}
	if picture != "" {
		result["image"] = picture
	}
	answer(result)
}

var errClientCancelled = errors.New("cancelled")

func clientArgText(args map[string]any, key string, limit int) string {
	value, _ := args[key].(string)
	value = strings.Join(strings.Fields(value), " ")
	return truncateText(value, limit)
}

func truncateText(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit]) + "…"
}

// netCheckTarget reads the host and ports to check; only names and
// addresses, never anything a shell could read as more.
func netCheckTarget(args map[string]any) (string, []int, error) {
	raw := strings.TrimSpace(clientArgText(args, "target", 300))
	for _, scheme := range []string{"https://", "http://", "ssh://"} {
		raw = strings.TrimPrefix(raw, scheme)
	}
	if cut := strings.IndexAny(raw, "/?#"); cut >= 0 {
		raw = raw[:cut]
	}
	host, ports := raw, []int{}
	if splitHost, port, err := net.SplitHostPort(raw); err == nil {
		number, convErr := strconv.Atoi(port)
		if convErr != nil || number < 1 || number > 65535 {
			return "", nil, errors.New("bad port")
		}
		host, ports = splitHost, append(ports, number)
	}
	host = strings.Trim(host, "[]")
	if net.ParseIP(host) == nil && !clientHostName.MatchString(host) {
		return "", nil, errors.New("bad target")
	}
	if list, ok := args["ports"].([]any); ok {
		for _, value := range list {
			number, ok := value.(float64)
			if ok && number >= 1 && number <= 65535 && number == float64(int(number)) {
				ports = append(ports, int(number))
			}
		}
	}
	seen, unique := map[int]bool{}, []int{}
	for _, port := range ports {
		if !seen[port] && len(unique) < 6 {
			seen[port] = true
			unique = append(unique, port)
		}
	}
	if len(unique) == 0 {
		unique = []int{22, 80, 443}
	}
	return host, unique, nil
}

func joinPorts(ports []int) string {
	parts := make([]string, len(ports))
	for index, port := range ports {
		parts[index] = strconv.Itoa(port)
	}
	return strings.Join(parts, ", ")
}

func netCheck(ctx context.Context, args map[string]any) (string, error) {
	host, ports, err := netCheckTarget(args)
	if err != nil {
		return "", err
	}
	lines := []string{"target: " + host}
	fake := false
	if net.ParseIP(host) == nil {
		lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
		started := time.Now()
		addresses, lookupErr := net.DefaultResolver.LookupIPAddr(lookup, host)
		cancel()
		if lookupErr != nil {
			lines = append(lines, fmt.Sprintf("dns: failed after %d ms: %v", time.Since(started).Milliseconds(), lookupErr))
		} else {
			found := []string{}
			for _, address := range addresses {
				found = append(found, address.IP.String())
				fake = fake || fakeIPRange.Contains(address.IP)
			}
			lines = append(lines, fmt.Sprintf("dns: %s (%d ms)", strings.Join(found, ", "), time.Since(started).Milliseconds()))
		}
	} else {
		fake = fakeIPRange.Contains(net.ParseIP(host))
	}
	dialer := net.Dialer{Timeout: 4 * time.Second}
	for _, port := range ports {
		started := time.Now()
		connection, dialErr := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if dialErr != nil {
			lines = append(lines, fmt.Sprintf("tcp %d: failed after %d ms: %v", port, time.Since(started).Milliseconds(), dialErr))
			continue
		}
		local := connection.LocalAddr().String()
		_ = connection.Close()
		lines = append(lines, fmt.Sprintf("tcp %d: connected in %d ms (local %s)", port, time.Since(started).Milliseconds(), local))
	}
	if fake {
		lines = append(lines, "note: the name resolves into 198.18.0.0/15, the range proxies in fake-IP/TUN mode (such as Clash) use; a connected TCP port may only mean the proxy answered, not the server")
	}
	if args["trace"] == true {
		trace, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		// Run tracert directly (not via cmd.exe) so CommandContext terminates
		// tracert itself on timeout without leaving an orphan child process.
		command := exec.CommandContext(trace, "tracert.exe", "-d", "-h", "15", "-w", "700", host)
		command.SysProcAttr = hiddenProcess()
		output, _ := command.Output()
		lines = append(lines, "tracert:\n"+strings.TrimSpace(truncateText(string(output), 4000)))
	}
	return strings.Join(lines, "\n"), nil
}

func readClipboardText() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	opened := false
	for attempt := 0; attempt < 5 && !opened; attempt++ {
		if ok, _, _ := user32.NewProc("OpenClipboard").Call(0); ok != 0 {
			opened = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !opened {
		return "", errors.New("the clipboard is busy")
	}
	defer user32.NewProc("CloseClipboard").Call()
	const cfUnicodeText = 13
	handle, _, _ := user32.NewProc("GetClipboardData").Call(cfUnicodeText)
	if handle == 0 {
		return "", errors.New("there is no text on the clipboard")
	}
	pointer, _, _ := kernel32.NewProc("GlobalLock").Call(handle)
	if pointer == 0 {
		return "", errors.New("the clipboard could not be read")
	}
	defer kernel32.NewProc("GlobalUnlock").Call(handle)
	size, _, _ := kernel32.NewProc("GlobalSize").Call(handle)
	// Windows-owned memory, never a Go-heap pointer.
	address := *(*unsafe.Pointer)(unsafe.Pointer(&pointer))
	units := unsafe.Slice((*uint16)(address), int(size/2))
	for index, unit := range units {
		if unit == 0 {
			units = units[:index]
			break
		}
	}
	text := string(utf16.Decode(units))
	if strings.TrimSpace(text) == "" {
		return "", errors.New("there is no text on the clipboard")
	}
	return truncateText(text, clientTextLimit), nil
}

// attachFile lets the user pick one text file in the native dialog.
func (w *Window) attachFile(args map[string]any) (string, error) {
	picked := make(chan string, 1)
	ui(func() { path, _ := w.app.askOpenPath(w, clientArgText(args, "reason", 120)); picked <- path })
	path := <-picked
	if path == "" {
		return "", errClientCancelled
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", errors.New("the file could not be read")
	}
	if info.Size() > clientFileLimit {
		return "", fmt.Errorf("the file is %d KB; at most %d KB can be attached", info.Size()>>10, clientFileLimit>>10)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("the file could not be read")
	}
	text, ok := fileText(data)
	if !ok {
		return "", errors.New("the file is not text")
	}
	return fmt.Sprintf("file: %s (%d bytes)\n\n%s", filepath.Base(path), len(data), truncateText(text, clientTextLimit)), nil
}

// fileText reads UTF-8 or UTF-16 (with a byte order mark); binary is refused.
func fileText(data []byte) (string, bool) {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		units := make([]uint16, (len(data)-2)/2)
		for index := range units {
			units[index] = uint16(data[2+index*2]) | uint16(data[3+index*2])<<8
		}
		return string(utf16.Decode(units)), true
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return "", false
	}
	return string(data), true
}

func (a *App) askOpenPath(w *Window, reason string) (string, bool) {
	buffer := make([]uint16, 32768)
	filter := utf16.Encode([]rune(a.t("文本文件", "Text files") + "\x00*.txt;*.log;*.conf;*.cfg;*.ini;*.json;*.yaml;*.yml;*.xml;*.csv;*.md;*.env;*.sh;*.ps1\x00" + a.t("所有文件", "All files") + "\x00*.*\x00\x00"))
	title := a.t("选择要交给 AI 的文件", "Choose a file for the AI")
	if reason != "" {
		title += " — " + reason
	}
	titlePointer, _ := windows.UTF16PtrFromString(title)
	const ofnFileMustExist = 0x00001000
	dialog := openFileName{
		Owner:   w.hwnd,
		Filter:  &filter[0],
		File:    &buffer[0],
		MaxFile: uint32(len(buffer)),
		Title:   titlePointer,
		Flags:   ofnFileMustExist | ofnHideReadOnly | ofnNoChangeDir | ofnPathMustExist | ofnExplorer,
	}
	dialog.StructSize = uint32(unsafe.Sizeof(dialog))
	if picked, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&dialog))); picked == 0 {
		return "", false
	}
	return windows.UTF16ToString(buffer), true
}

// captureSnip opens the Windows snipping overlay and waits for the snip to
// reach the clipboard.
func captureSnip(ctx context.Context) (string, error) {
	before, _, _ := procGetClipboardSequenceNum.Call()
	shellOpen("ms-screenclip:")
	const cfDIB = 8
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(90 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-deadline:
			return "", errClientCancelled
		case <-ticker.C:
			now, _, _ := procGetClipboardSequenceNum.Call()
			if now == before {
				continue
			}
			if available, _, _ := procIsClipboardFormatAvailble.Call(cfDIB); available == 0 {
				before = now
				continue
			}
			picture, err := clipboardImage()
			if err != nil {
				return "", err
			}
			return encodeSnip(picture)
		}
	}
}

func clipboardImage() (image.Image, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := user32.NewProc("OpenClipboard").Call(0); ok == 0 {
		return nil, errors.New("the clipboard is busy")
	}
	defer user32.NewProc("CloseClipboard").Call()
	const cfDIB = 8
	handle, _, _ := user32.NewProc("GetClipboardData").Call(cfDIB)
	if handle == 0 {
		return nil, errors.New("there is no picture on the clipboard")
	}
	pointer, _, _ := kernel32.NewProc("GlobalLock").Call(handle)
	if pointer == 0 {
		return nil, errors.New("the clipboard could not be read")
	}
	defer kernel32.NewProc("GlobalUnlock").Call(handle)
	size, _, _ := kernel32.NewProc("GlobalSize").Call(handle)
	address := *(*unsafe.Pointer)(unsafe.Pointer(&pointer))
	data := append([]byte(nil), unsafe.Slice((*byte)(address), int(size))...)
	return decodeDIB(data)
}

// decodeDIB reads an uncompressed 24- or 32-bit device-independent bitmap,
// which is what the snipping tool puts on the clipboard.
func decodeDIB(data []byte) (image.Image, error) {
	if len(data) < 40 {
		return nil, errors.New("unreadable picture")
	}
	le32 := func(offset int) int32 {
		return int32(uint32(data[offset]) | uint32(data[offset+1])<<8 | uint32(data[offset+2])<<16 | uint32(data[offset+3])<<24)
	}
	headerSize := int(le32(0))
	width, height := int(le32(4)), int(le32(8))
	bits := int(uint16(data[14]) | uint16(data[15])<<8)
	compression := le32(16)
	topDown := height < 0
	if topDown {
		height = -height
	}
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 || (bits != 24 && bits != 32) || (compression != 0 && compression != 3) || headerSize < 40 {
		return nil, errors.New("unsupported picture format")
	}
	offset := headerSize
	if compression == 3 && headerSize == 40 {
		offset += 12 // the three colour masks follow a plain header
	}
	stride := ((width*bits + 31) / 32) * 4
	if offset+stride*height > len(data) {
		return nil, errors.New("truncated picture")
	}
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	step := bits / 8
	for y := 0; y < height; y++ {
		row := y
		if !topDown {
			row = height - 1 - y
		}
		line := data[offset+row*stride:]
		for x := 0; x < width; x++ {
			pixel := line[x*step:]
			picture.SetNRGBA(x, y, color.NRGBA{R: pixel[2], G: pixel[1], B: pixel[0], A: 255})
		}
	}
	return picture, nil
}

// encodeSnip scales a large snip down and returns it as a data URL: PNG,
// or JPEG when the PNG is too big to send.
func encodeSnip(picture image.Image) (string, error) {
	bounds := picture.Bounds()
	if side := max(bounds.Dx(), bounds.Dy()); side > clientImageMaxSide {
		picture = scaleDown(picture, float64(clientImageMaxSide)/float64(side))
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, picture); err != nil {
		return "", err
	}
	if buffer.Len() <= clientImageBytes {
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buffer.Bytes()), nil
	}
	buffer.Reset()
	if err := jpeg.Encode(&buffer, picture, &jpeg.Options{Quality: 80}); err != nil {
		return "", err
	}
	if buffer.Len() > clientImageBytes {
		return "", errors.New("the snip is too large")
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buffer.Bytes()), nil
}

func scaleDown(picture image.Image, ratio float64) image.Image {
	bounds := picture.Bounds()
	width, height := max(1, int(float64(bounds.Dx())*ratio)), max(1, int(float64(bounds.Dy())*ratio))
	scaled := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			scaled.Set(x, y, picture.At(bounds.Min.X+int(float64(x)/ratio), bounds.Min.Y+int(float64(y)/ratio)))
		}
	}
	return scaled
}
