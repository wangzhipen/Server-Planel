//go:build windows

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

// Panel is one server the client can connect to. Port is its local gateway's;
// CertPin is the certificate fingerprint accepted for a panel whose certificate
// the system does not trust.
type Panel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Port    int    `json:"port,omitempty"`
	CertPin string `json:"certPin,omitempty"`
	// Icon is a small picture the user chose, as a data URL.
	Icon string `json:"icon,omitempty"`
	// What the panel last said about its hosts, for when it can't be asked.
	LastHosts []trayHost `json:"lastHosts,omitempty"`
	LastSeen  int64      `json:"lastSeen,omitempty"`
}

// Theme is what the interface last showed, so the window's first paint matches.
type Theme struct {
	Dark  bool     `json:"dark"`
	BgRGB [3]uint8 `json:"bgRGB"`
}

// DetachedWindow is a page moved to a window of its own, which comes back after a restart.
type DetachedWindow struct {
	ID    string     `json:"id"`
	Panel string     `json:"panel"`
	Path  string     `json:"path"`
	Place *Placement `json:"place,omitempty"`
	Top   bool       `json:"top,omitempty"`
}

// Placement is a window's restored bounds.
type Placement struct {
	X   int32 `json:"x"`
	Y   int32 `json:"y"`
	W   int32 `json:"w"`
	H   int32 `json:"h"`
	Max bool  `json:"max"`
}

// Config is the client's settings on disk. It never holds a credential: the
// login is kept apart, sealed to this Windows account (see Gateway).
type Config struct {
	Panels        []Panel          `json:"panels"`
	Current       string           `json:"current"`
	HomePort      int              `json:"homePort,omitempty"`
	SaveDir       string           `json:"saveDir,omitempty"`
	CloseAction   string           `json:"closeAction"` // ask, tray or quit
	Autostart     bool             `json:"autostart"`
	Notify        bool             `json:"notify"`
	Hotkey        bool             `json:"hotkey"`
	HotkeyShow    string           `json:"hotkeyShow,omitempty"`
	HotkeyPalette string           `json:"hotkeyPalette,omitempty"`
	UpdateChannel string           `json:"updateChannel,omitempty"` // empty is stable, or beta
	SkipVersion   string           `json:"skipVersion,omitempty"`   // gone back from, so not taken again
	RolledBack    string           `json:"rolledBack,omitempty"`    // not yet told to the user
	PrevVersion   string           `json:"prevVersion,omitempty"`
	Zoom          float64          `json:"zoom"`
	Lang          string           `json:"lang"`
	Theme         Theme            `json:"theme"`
	Window        *Placement       `json:"window,omitempty"`
	Detached      []DetachedWindow `json:"detached,omitempty"`
}

var (
	configMu     sync.Mutex
	dataDirVal   string
	debugPortVal int
)

func lightTheme() Theme {
	return Theme{BgRGB: [3]uint8{243, 241, 236}}
}

func dataDir() string {
	if dataDirVal != "" {
		return dataDirVal
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, "ServerPanel")
}

func configPath() string { return filepath.Join(dataDir(), "config.json") }

func defaultLang() string {
	id, _, _ := procGetUserDefaultUILanguage.Call()
	if id&0xFF == 0x04 {
		return "zh-CN"
	}
	return "en-US"
}

func loadConfig() *Config {
	config := &Config{CloseAction: "ask", Notify: true, Hotkey: true, Zoom: 1, Lang: defaultLang(), Theme: lightTheme()}
	raw, err := os.ReadFile(configPath())
	if err == nil {
		if json.Unmarshal(raw, config) != nil {
			logf("config unreadable, starting clean")
		}
	}
	if _, _, ok := parseHotkey(config.HotkeyShow); !ok {
		config.HotkeyShow = defaultShowHotkey
	}
	if _, _, ok := parseHotkey(config.HotkeyPalette); !ok || config.HotkeyPalette == config.HotkeyShow {
		config.HotkeyPalette = defaultPaletteHotkey
	}
	if config.Zoom < 0.5 || config.Zoom > 2 {
		config.Zoom = 1
	}
	if config.Theme.BgRGB == ([3]uint8{}) {
		config.Theme = lightTheme()
	}
	return config
}

func (c *Config) save() {
	configMu.Lock()
	defer configMu.Unlock()
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(dataDir(), 0o700); err != nil {
		logf("create data dir: %v", err)
		return
	}
	// Write-then-rename, so a crash never leaves half a config behind.
	tmp := configPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		logf("write config: %v", err)
		return
	}
	if err := os.Rename(tmp, configPath()); err != nil {
		logf("replace config: %v", err)
	}
}

func (c *Config) panel(id string) *Panel {
	for index := range c.Panels {
		if c.Panels[index].ID == id {
			return &c.Panels[index]
		}
	}
	return nil
}

// label is how the panel is called wherever several are in view.
const maxPanelIcon = 48 << 10

// validPanelIcon accepts what the page's own resizing produces and nothing else:
// a data URL small enough for the state pushed to every window.
func validPanelIcon(icon string) bool {
	if icon == "" {
		return true
	}
	if len(icon) > maxPanelIcon {
		return false
	}
	for _, prefix := range []string{"data:image/png;base64,", "data:image/webp;base64,"} {
		if strings.HasPrefix(icon, prefix) {
			data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(icon, prefix))
			return err == nil && len(data) > 0
		}
	}
	return false
}

func cleanPanelName(name string) string {
	name = strings.Join(strings.FieldsFunc(name, func(char rune) bool { return unicode.IsControl(char) }), " ")
	name = strings.TrimSpace(name)
	if runes := []rune(name); len(runes) > 40 {
		name = string(runes[:40])
	}
	return name
}

func (p *Panel) label() string {
	if p.Name != "" {
		return p.Name
	}
	return strings.TrimPrefix(strings.TrimPrefix(p.URL, "https://"), "http://")
}

func (c *Config) currentPanel() *Panel {
	if p := c.panel(c.Current); p != nil {
		return p
	}
	if len(c.Panels) > 0 {
		return &c.Panels[0]
	}
	return nil
}

// normalizePanelURL turns what someone types ("1.2.3.4:8080", "http://x/app")
// into a bare origin.
func normalizePanelURL(input string) (string, error) {
	text := strings.TrimSpace(input)
	if text == "" {
		return "", errors.New("empty")
	}
	if !strings.Contains(text, "://") {
		text = "http://" + text
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("invalid")
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

func originOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

func newPanelID(origin string) string {
	safe := strings.NewReplacer("://", "-", ":", "-", ".", "-", "[", "", "]", "").Replace(origin)
	return fmt.Sprintf("p-%s", safe)
}

// browserArgs must be the same for every WebView in the process. The interface
// runs on loopback, which browsers treat as secure, so clipboard and crypto work
// whatever the panel's own address is.
func browserArgs(debugPort int) []string {
	args := []string{"--disable-features=msSmartScreenProtection,msEdgeTranslate"}
	if debugPort > 0 {
		args = append(args, fmt.Sprintf("--remote-debugging-port=%d", debugPort))
	}
	return args
}
