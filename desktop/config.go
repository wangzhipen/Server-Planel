//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Panel is one server the client can connect to. The origin doubles as the
// identity the bridge checks every privileged message against.
type Panel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Theme is what the panel last showed, so the title bar and the first paint
// match it before the page has loaded.
type Theme struct {
	Dark    bool     `json:"dark"`
	Bg      string   `json:"bg"`
	Bar     string   `json:"bar"`
	Fg      string   `json:"fg"`
	Muted   string   `json:"muted"`
	Border  string   `json:"border"`
	Primary string   `json:"primary"`
	Surface string   `json:"surface"`
	Hover   string   `json:"hover"`
	BgRGB   [3]uint8 `json:"bgRGB"`
}

// Placement is a window's restored bounds.
type Placement struct {
	X   int32 `json:"x"`
	Y   int32 `json:"y"`
	W   int32 `json:"w"`
	H   int32 `json:"h"`
	Max bool  `json:"max"`
}

// Config is the client's only state on disk. It never holds a credential: the
// login lives in the WebView profile as the panel's own cookie.
type Config struct {
	Panels      []Panel    `json:"panels"`
	Current     string     `json:"current"`
	CloseAction string     `json:"closeAction"` // ask, tray or quit
	Autostart   bool       `json:"autostart"`
	Notify      bool       `json:"notify"`
	Hotkey      bool       `json:"hotkey"`
	Zoom        float64    `json:"zoom"`
	Lang        string     `json:"lang"`
	Theme       Theme      `json:"theme"`
	Window      *Placement `json:"window,omitempty"`
}

var (
	configMu   sync.Mutex
	dataDirVal string
)

func lightTheme() Theme {
	return Theme{
		Bg: "hsl(43 23% 94%)", Bar: "hsl(43 20% 90%)", Fg: "hsl(40 10% 15%)", Muted: "hsl(43 6% 42%)",
		Border: "hsl(43 21% 86.5%)", Primary: "hsl(145 18% 42%)", Surface: "hsl(43 30% 98%)", Hover: "hsl(43 15% 85%)",
		BgRGB: [3]uint8{243, 241, 236},
	}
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
	if config.Zoom < 0.5 || config.Zoom > 2 {
		config.Zoom = 1
	}
	if config.Theme.Bg == "" {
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

// browserArgs must be the same for every WebView in the process. Plain HTTP
// panels are listed so that clipboard, crypto and similar APIs keep working
// until the panel moves to HTTPS.
func (c *Config) browserArgs(debugPort int) []string {
	args := []string{"--disable-features=msSmartScreenProtection,msEdgeTranslate"}
	var insecure []string
	for _, panel := range c.Panels {
		if strings.HasPrefix(panel.URL, "http://") {
			insecure = append(insecure, panel.URL)
		}
	}
	if len(insecure) > 0 {
		args = append(args, "--unsafely-treat-insecure-origin-as-secure="+strings.Join(insecure, ","))
	}
	if debugPort > 0 {
		args = append(args, fmt.Sprintf("--remote-debugging-port=%d", debugPort))
	}
	return args
}
