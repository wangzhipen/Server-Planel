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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// PanelAddress is one way to reach a panel. CertPin is the certificate fingerprint
// accepted for an address whose certificate the system does not trust.
type PanelAddress struct {
	URL     string `json:"url"`
	CertPin string `json:"certPin,omitempty"`
}

// Panel is one server the client can connect to. Port is its local gateway's;
// URL and CertPin are the address in use, and Addresses every address it has,
// in the order they are tried.
type Panel struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	URL       string         `json:"url"`
	Port      int            `json:"port,omitempty"`
	CertPin   string         `json:"certPin,omitempty"`
	Addresses []PanelAddress `json:"addresses,omitempty"`
	// Icon is a small picture the user chose, as a data URL.
	Icon string `json:"icon,omitempty"`
	// What the panel last said about its hosts, for when it can't be asked.
	LastHosts []trayHost `json:"lastHosts,omitempty"`
	LastSeen  int64      `json:"lastSeen,omitempty"`
	// Grants are the sensitive abilities this panel's pages may use without
	// asking again (see consent.go).
	Grants []string `json:"grants,omitempty"`
}

// Theme is what the interface last showed, so the window's first paint matches.
type Theme struct {
	Dark  bool     `json:"dark"`
	BgRGB [3]uint8 `json:"bgRGB"`
	Look  Look     `json:"look"`
}

// Look is the palette, backdrop, photos and AI answer style last chosen in any
// panel. Each panel's pages keep their preferences on their own local port,
// so the client hands its look to every page as it loads: the connect
// screen, a panel's sign-in and a panel opened for the first time look the
// same as the rest.
type Look struct {
	Palette  string `json:"palette,omitempty"`
	Backdrop string `json:"backdrop,omitempty"`
	AIAnswer string `json:"aiAnswer,omitempty"`
	// Photo and PhotoDark are a theme set's photographs from the panel's
	// library; one a person uploaded stays with its own panel.
	Photo     string `json:"photo,omitempty"`
	PhotoDark string `json:"photoDark,omitempty"`
	// Set is false until a page has reported a look, so a new install
	// leaves the pages' own preferences alone.
	Set bool `json:"set,omitempty"`
}

// clean keeps the look to short plain names; the page checks them again.
func (l Look) clean() Look {
	name := func(value string) string {
		if len(value) > 32 {
			return ""
		}
		for _, r := range value {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return ""
			}
		}
		return value
	}
	return Look{Palette: name(l.Palette), Backdrop: name(l.Backdrop), AIAnswer: name(l.AIAnswer), Photo: name(l.Photo), PhotoDark: name(l.PhotoDark), Set: true}
}

// clientLook is the look the gateways hand to pages, read off the UI thread.
var clientLook atomic.Pointer[Look]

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
	Panels        []Panel `json:"panels"`
	Current       string  `json:"current"`
	HomePort      int     `json:"homePort,omitempty"`
	SaveDir       string  `json:"saveDir,omitempty"`
	CloseAction   string  `json:"closeAction"` // ask, tray or quit
	Autostart     bool    `json:"autostart"`
	Notify        bool    `json:"notify"`
	Hotkey        bool    `json:"hotkey"`
	HotkeyShow    string  `json:"hotkeyShow,omitempty"`
	HotkeyPalette string  `json:"hotkeyPalette,omitempty"`
	HotkeyDrop    string  `json:"hotkeyDrop,omitempty"`
	HotkeyAI      string  `json:"hotkeyAI,omitempty"`
	UpdateChannel string  `json:"updateChannel,omitempty"` // empty is stable, or beta
	// UpdateSource is where updates come from instead of the panel (an HTTPS
	// address serving /desktop/update.json and the files); empty uses the
	// build's DefaultUpdateSource, then the panel (plan C2).
	UpdateSource string           `json:"updateSource,omitempty"`
	Proxy        string           `json:"proxy,omitempty"`       // empty is direct, "system", or a proxy URL
	SkipVersion  string           `json:"skipVersion,omitempty"` // gone back from, so not taken again
	RolledBack   string           `json:"rolledBack,omitempty"`  // not yet told to the user
	PrevVersion  string           `json:"prevVersion,omitempty"`
	Zoom         float64          `json:"zoom"`
	Lang         string           `json:"lang"`
	Theme        Theme            `json:"theme"`
	Window       *Placement       `json:"window,omitempty"`
	Detached     []DetachedWindow `json:"detached,omitempty"`
	MutedUntil   int64            `json:"mutedUntil,omitempty"` // notifications paused until then (unix seconds)
	Snoozed      map[string]int64 `json:"snoozed,omitempty"`    // one notification's key, quiet until then
	Recent       []RecentPage     `json:"recent,omitempty"`     // for the taskbar's jump list
	Lock         LockSettings     `json:"lock"`
	MiniHosts    []string         `json:"miniHosts,omitempty"`  // the hosts the mini monitor shows; empty is all
	LocalRoots   []LocalRoot      `json:"localRoots,omitempty"` // folders the file manager's local pane may open
	AIRoots      []LocalRoot      `json:"aiRoots,omitempty"`    // folders the AI assistant may work in (DA1)
	AIShell      string           `json:"aiShell,omitempty"`    // the assistant terminals shell: empty (Git Bash, else PowerShell), bash, powershell or cmd (D10)
	// Downloads at once, and their shared speed limit in KB/s (0 is none).
	DownloadConcurrency int `json:"downloadConcurrency,omitempty"`
	DownloadRateKB      int `json:"downloadRateKB,omitempty"`
	// Local ports forwarded to hosts through the panel.
	Forwards []Forward `json:"forwards,omitempty"`
}

// RecentPage is a page of a panel opened lately, offered again from the taskbar.
type RecentPage struct {
	Panel string `json:"panel"`
	Path  string `json:"path"`
	Title string `json:"title"`
}

// LockSettings say when the client covers itself until Windows Hello lets the person back in.
type LockSettings struct {
	Enabled     bool `json:"enabled"`
	IdleMinutes int  `json:"idleMinutes,omitempty"` // away from the computer this long; 0 is never
	WithWindows bool `json:"withWindows"`           // when Windows itself locks
	Locked      bool `json:"locked,omitempty"`      // locked when the program last ran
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
	if recorded := recordedDataDir(); recorded != "" {
		return recorded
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
	if _, _, ok := parseHotkey(config.HotkeyDrop); !ok || config.HotkeyDrop == config.HotkeyShow || config.HotkeyDrop == config.HotkeyPalette {
		config.HotkeyDrop = defaultDropHotkey
	}
	if _, _, ok := parseHotkey(config.HotkeyAI); !ok || config.HotkeyAI == config.HotkeyShow || config.HotkeyAI == config.HotkeyPalette || config.HotkeyAI == config.HotkeyDrop {
		config.HotkeyAI = defaultAIHotkey
	}
	if config.Lock.IdleMinutes < 0 || config.Lock.IdleMinutes > 240 {
		config.Lock.IdleMinutes = 15
	}
	if config.Zoom < 0.5 || config.Zoom > 2 {
		config.Zoom = 1
	}
	if config.Theme.BgRGB == ([3]uint8{}) {
		config.Theme = lightTheme()
	}
	if config.Theme.Look.Set {
		config.Theme.Look = config.Theme.Look.clean()
	}
	look := config.Theme.Look
	clientLook.Store(&look)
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

// addressList is every address of the panel, the one in use among them. A panel
// saved before it could have several has only that one.
func (p *Panel) addressList() []PanelAddress {
	for _, address := range p.Addresses {
		if address.URL == p.URL {
			return p.Addresses
		}
	}
	return append([]PanelAddress{{URL: p.URL, CertPin: p.CertPin}}, p.Addresses...)
}

func (p *Panel) hasAddress(origin string) bool {
	return slices.ContainsFunc(p.addressList(), func(address PanelAddress) bool { return address.URL == origin })
}

// useAddress makes an address the one in use, adding it if it is new.
func (p *Panel) useAddress(origin, pin string) {
	list := slices.Clone(p.addressList())
	index := slices.IndexFunc(list, func(address PanelAddress) bool { return address.URL == origin })
	if index < 0 {
		list = append(list, PanelAddress{URL: origin, CertPin: pin})
	} else {
		list[index].CertPin = pin
	}
	p.Addresses, p.URL, p.CertPin = list, origin, pin
}

// dropAddress removes an address, never the last. Without the one in use the
// panel goes on at the next.
func (p *Panel) dropAddress(origin string) bool {
	list := p.addressList()
	kept := slices.DeleteFunc(slices.Clone(list), func(address PanelAddress) bool { return address.URL == origin })
	if len(list) < 2 || len(kept) == len(list) {
		return false
	}
	p.Addresses = kept
	if p.URL == origin {
		p.URL, p.CertPin = kept[0].URL, kept[0].CertPin
	}
	return true
}

// failoverCandidates are the addresses to try when the one in use stops answering,
// in order. Moving from HTTPS to plain HTTP would quietly expose the login, so
// only the person can choose that.
func failoverCandidates(list []PanelAddress, active string) []PanelAddress {
	candidates := []PanelAddress{}
	for _, address := range list {
		if address.URL == active || (strings.HasPrefix(active, "https://") && !strings.HasPrefix(address.URL, "https://")) {
			continue
		}
		candidates = append(candidates, address)
	}
	return candidates
}

func (c *Config) panelAt(origin string) *Panel {
	for index := range c.Panels {
		if c.Panels[index].hasAddress(origin) {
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
