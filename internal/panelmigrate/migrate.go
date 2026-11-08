// Package panelmigrate moves the panel to another server: it marks the
// database with a secret before the backup that carries it over, tells
// whether the new panel is up with that backup restored, and hands every
// Agent over to it.
//
// The hand-over is staged on each host ahead of time. A small watcher on the
// host waits until the new address proves it holds the secret (a hash over
// the secret and a fresh nonce, answered only by a panel on another machine,
// so the old panel cannot be used as an oracle) and only then points the
// Agent at it, checks the result with the Agent itself and restarts it. Until
// then nothing on the host changes, and cancelling removes the watcher.
package panelmigrate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const settingKey = "panel.migration"

var (
	ErrInvalid   = errors.New("invalid migration request")
	ErrNone      = errors.New("no panel migration is in progress")
	ErrBusy      = errors.New("the Agents are being handed over; cancel that first")
	ErrNoBackup  = errors.New("the panel backup service is not installed on this server")
	nonceFormat  = regexp.MustCompile(`^[a-f0-9]{16,64}$`)
	addressShape = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?$`)
)

// Host states.
const (
	StateStaged   = "staged"   // the watcher is installed and waiting
	StateWaiting  = "waiting"  // the watcher runs and the new panel has not answered yet
	StateSwitched = "switched" // the Agent now talks to the new panel
	StateFailed   = "failed"
	StateExpired  = "expired" // the watcher gave up after a week
	StateOffline  = "offline" // not reachable from here, usually because it switched
	StateLocal    = "local"   // the Agent on the panel's own machine stays
	StateSSH      = "ssh"     // reached over SSH; nothing to switch
	StateSkipped  = "skipped" // disabled host
	StateUnknown  = "unknown" // no watcher found on the host
)

type HostRef struct {
	ID, Name, OS, Mode string
	Enabled            bool
}

type HostState struct {
	HostID   string    `json:"hostId"`
	HostName string    `json:"hostName"`
	Platform string    `json:"platform"`
	State    string    `json:"state"`
	Message  string    `json:"message,omitempty"`
	At       time.Time `json:"at"`
}

type record struct {
	ID            string      `json:"id"`
	NewURL        string      `json:"newUrl"`
	Tag           string      `json:"tag"`
	SourceMachine string      `json:"sourceMachine"`
	By            string      `json:"by"`
	CreatedAt     time.Time   `json:"createdAt"`
	HandoverAt    *time.Time  `json:"handoverAt,omitempty"`
	Hosts         []HostState `json:"hosts"`
}

// View is what the settings page shows; the secret never leaves the panel.
type View struct {
	Active     bool        `json:"active"`
	ID         string      `json:"id,omitempty"`
	NewURL     string      `json:"newUrl,omitempty"`
	By         string      `json:"by,omitempty"`
	CreatedAt  *time.Time  `json:"createdAt,omitempty"`
	HandoverAt *time.Time  `json:"handoverAt,omitempty"`
	OnSource   bool        `json:"onSource"`
	Hosts      []HostState `json:"hosts"`
}

// Check is what the new address answered.
type Check struct {
	Reachable bool   `json:"reachable"`
	Ready     bool   `json:"ready"`
	Proven    bool   `json:"proven"`
	Version   string `json:"version,omitempty"`
	Message   string `json:"message"`
}

type Store interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

type Service struct {
	Store Store
	Hosts func(context.Context) []HostRef
	// Linux runs a script as root on a host; Windows runs PowerShell.
	Linux   func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)
	Windows func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error)
	// RequestBackup asks for a fresh panel backup (it carries the secret).
	RequestBackup func() error
	// MachineID identifies this machine (/etc/machine-id).
	MachineID func() string
	Client    *http.Client
	Now       func() time.Time
	mu        sync.Mutex
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) machine() string {
	if s.MachineID == nil {
		return ""
	}
	return strings.TrimSpace(s.MachineID())
}

func randomHex(n int) string {
	buffer := make([]byte, n)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

// Proof is the answer to a nonce for a secret.
func Proof(tag, nonce string) string {
	sum := sha256.Sum256([]byte(tag + ":" + nonce + ":proof"))
	return hex.EncodeToString(sum[:])
}

// allowLoopback lets tests use a local server as the new panel.
var allowLoopback bool

// NormalizeURL checks the new panel's address: http(s)://host[:port], no path.
func NormalizeURL(raw string) (string, error) {
	value := strings.TrimRight(strings.TrimSpace(raw), "/")
	if !addressShape.MatchString(value) {
		return "", fmt.Errorf("%w: the address must look like http://203.0.113.10:8080 (no path)", ErrInvalid)
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("%w: address", ErrInvalid)
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "localhost", "127.0.0.1", "0.0.0.0":
		if allowLoopback {
			break
		}
		return "", fmt.Errorf("%w: use an address the hosts can reach, not %s", ErrInvalid, parsed.Hostname())
	}
	return value, nil
}

func (s *Service) load(ctx context.Context) (*record, error) {
	if s.Store == nil {
		return nil, ErrNone
	}
	raw, ok, err := s.Store.Get(ctx, settingKey)
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var item record
	if err := json.Unmarshal([]byte(raw), &item); err != nil || item.Tag == "" {
		return nil, nil
	}
	return &item, nil
}

func (s *Service) save(ctx context.Context, item *record) error {
	if item == nil {
		return s.Store.SetMany(ctx, map[string]string{settingKey: ""})
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	return s.Store.SetMany(ctx, map[string]string{settingKey: string(raw)})
}

func (s *Service) view(item *record) View {
	if item == nil {
		return View{Hosts: []HostState{}}
	}
	created := item.CreatedAt
	hosts := append([]HostState{}, item.Hosts...)
	return View{Active: true, ID: item.ID, NewURL: item.NewURL, By: item.By, CreatedAt: &created, HandoverAt: item.HandoverAt, OnSource: item.SourceMachine != "" && item.SourceMachine == s.machine(), Hosts: hosts}
}

func (s *Service) Get(ctx context.Context) (View, error) {
	item, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	return s.view(item), nil
}

// Start records the new address and a fresh secret, then asks for the panel
// backup that carries them to the new server.
func (s *Service) Start(ctx context.Context, newURL, by string) (View, error) {
	address, err := NormalizeURL(newURL)
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	if current != nil && current.HandoverAt != nil {
		return View{}, ErrBusy
	}
	if s.machine() == "" {
		return View{}, fmt.Errorf("%w: this server has no machine ID (/etc/machine-id)", ErrInvalid)
	}
	item := &record{ID: "mig-" + randomHex(4), NewURL: address, Tag: randomHex(32), SourceMachine: s.machine(), By: by, CreatedAt: s.now(), Hosts: []HostState{}}
	if err := s.save(ctx, item); err != nil {
		return View{}, err
	}
	if s.RequestBackup == nil {
		return s.view(item), ErrNoBackup
	}
	if err := s.RequestBackup(); err != nil {
		return s.view(item), fmt.Errorf("%w: %v", ErrNoBackup, err)
	}
	return s.view(item), nil
}

// Answer is the proof this panel gives for a nonce. Only a panel restored on
// another machine answers, so the old one cannot vouch for an impostor.
func (s *Service) Answer(ctx context.Context, nonce string) (string, bool) {
	if !nonceFormat.MatchString(nonce) {
		return "", false
	}
	item, err := s.load(ctx)
	if err != nil || item == nil {
		return "", false
	}
	machine := s.machine()
	if machine == "" || machine == item.SourceMachine {
		return "", false
	}
	return Proof(item.Tag, nonce), true
}

// CheckNew asks the new address whether it is ready and holds the secret.
func (s *Service) CheckNew(ctx context.Context) (Check, error) {
	item, err := s.load(ctx)
	if err != nil {
		return Check{}, err
	}
	if item == nil {
		return Check{}, ErrNone
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil}}
	}
	get := func(path string) (int, []byte, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, item.NewURL+path, nil)
		if err != nil {
			return 0, nil, err
		}
		response, err := client.Do(request)
		if err != nil {
			return 0, nil, err
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		return response.StatusCode, body, nil
	}
	var check Check
	status, body, err := get("/ready")
	if err != nil {
		check.Message = "新面板地址连不上：" + err.Error()
		return check, nil
	}
	check.Reachable = true
	var ready struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	_ = json.Unmarshal(body, &ready)
	check.Ready, check.Version = status == http.StatusOK && ready.Status == "ready", ready.Version
	nonce := randomHex(16)
	status, body, err = get("/migration-proof?nonce=" + nonce)
	check.Proven = err == nil && status == http.StatusOK && strings.TrimSpace(string(body)) == Proof(item.Tag, nonce)
	switch {
	case !check.Ready:
		check.Message = "新面板已响应，但还没有就绪"
	case !check.Proven:
		check.Message = "新面板已就绪，但还没有恢复本次迁移的备份（或地址指向了这台旧面板）"
	default:
		check.Message = "新面板已就绪，且恢复了本次迁移的备份"
	}
	return check, nil
}

func isWindows(host HostRef) bool { return strings.Contains(strings.ToLower(host.OS), "windows") }

func (s *Service) state(host HostRef, state, message string) HostState {
	platform := "linux"
	if isWindows(host) {
		platform = "windows"
	}
	return HostState{HostID: host.ID, HostName: host.Name, Platform: platform, State: state, Message: message, At: s.now()}
}

// Handover stages the watcher on every Agent host.
func (s *Service) Handover(ctx context.Context) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	if item == nil {
		return View{}, ErrNone
	}
	if item.SourceMachine != s.machine() {
		return View{}, fmt.Errorf("%w: hand the Agents over from the old panel", ErrInvalid)
	}
	newHost := mustHost(item.NewURL)
	hosts := []HostRef{}
	if s.Hosts != nil {
		hosts = s.Hosts(ctx)
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].Name < hosts[j].Name })
	results := make([]HostState, len(hosts))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 6)
	for index, host := range hosts {
		switch {
		case !host.Enabled:
			results[index] = s.state(host, StateSkipped, "主机已停用")
			continue
		case !strings.EqualFold(host.Mode, "agent"):
			results[index] = s.state(host, StateSSH, "通过 SSH 连接，新面板用恢复的凭据直接连接；若主机防火墙只放行旧面板 IP，请加上新面板的 IP")
			continue
		}
		wg.Add(1)
		go func(index int, host HostRef) {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			results[index] = s.stage(ctx, host, item, newHost)
		}(index, host)
	}
	wg.Wait()
	now := s.now()
	item.HandoverAt, item.Hosts = &now, results
	if err := s.save(ctx, item); err != nil {
		return View{}, err
	}
	return s.view(item), nil
}

func mustHost(address string) string {
	parsed, _ := url.Parse(address)
	if parsed == nil {
		return ""
	}
	return parsed.Hostname()
}

// resultLine is the "__RESULT__ state message" line a script prints.
func resultLine(output string) (string, string) {
	for _, line := range strings.Split(output, "\n") {
		if _, after, ok := strings.Cut(strings.TrimSpace(line), "__RESULT__ "); ok {
			state, message, _ := strings.Cut(after, " ")
			return state, strings.TrimSpace(message)
		}
	}
	return "", ""
}

func clip(text string, n int) string {
	text = strings.TrimSpace(text)
	if len(text) > n {
		return text[:n]
	}
	return text
}

func (s *Service) run(ctx context.Context, host HostRef, linux, windows string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if isWindows(host) {
		if s.Windows == nil {
			return "", errors.New("Windows hosts cannot be reached")
		}
		return s.Windows(runCtx, host.ID, windows, 50*time.Second)
	}
	if s.Linux == nil {
		return "", errors.New("hosts cannot be reached")
	}
	output, _, err := s.Linux(runCtx, host.ID, asRoot(linux), 50*time.Second)
	return output, err
}

// asRoot runs a script under a non-interactive sh as root: Agent hosts type
// commands into an interactive shell, where a heredoc or exit would misbehave.
func asRoot(script string) string {
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(script)) + `' | base64 -d | $S sh`
}

func (s *Service) stage(ctx context.Context, host HostRef, item *record, newHost string) HostState {
	output, err := s.run(ctx, host, linuxStage(item.NewURL, newHost, item.Tag), windowsStage(item.NewURL, newHost, item.Tag))
	state, message := resultLine(output)
	switch {
	case state == StateStaged:
		return s.state(host, StateStaged, "已布置，等新面板就绪后自动切换")
	case state == StateLocal:
		return s.state(host, StateLocal, "这是旧面板本机的 Agent，不切换")
	case state != "":
		return s.state(host, StateFailed, message)
	case err != nil:
		return s.state(host, StateFailed, clip(err.Error(), 300))
	default:
		return s.state(host, StateFailed, clip(output, 300))
	}
}

// Refresh asks each staged host how its watcher is doing.
func (s *Service) Refresh(ctx context.Context) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	if item == nil {
		return View{}, ErrNone
	}
	refs := map[string]HostRef{}
	if s.Hosts != nil {
		for _, host := range s.Hosts(ctx) {
			refs[host.ID] = host
		}
	}
	var wg sync.WaitGroup
	for index := range item.Hosts {
		current := item.Hosts[index]
		switch current.State {
		case StateStaged, StateWaiting, StateOffline, StateUnknown:
		default:
			continue
		}
		host, ok := refs[current.HostID]
		if !ok {
			host = HostRef{ID: current.HostID, Name: current.HostName, Mode: "agent"}
			if current.Platform == "windows" {
				host.OS = "windows"
			}
		}
		wg.Add(1)
		go func(index int, host HostRef) {
			defer wg.Done()
			output, err := s.run(ctx, host, linuxStatus, windowsStatus)
			state, message := resultLine(output)
			next := item.Hosts[index]
			switch {
			case err != nil && state == "":
				next.State, next.Message = StateOffline, "连不上这台主机；它可能已切换到新面板"
			case state == "none":
				next.State, next.Message = StateUnknown, "主机上没有找到迁移任务"
			case state != "":
				next.State, next.Message = state, message
			}
			next.At = s.now()
			item.Hosts[index] = next
		}(index, host)
	}
	wg.Wait()
	if err := s.save(ctx, item); err != nil {
		return View{}, err
	}
	return s.view(item), nil
}

// Cancel removes the watchers it can still reach and forgets the migration.
// Hosts that already switched stay on the new panel.
func (s *Service) Cancel(ctx context.Context) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	if item == nil {
		return View{}, ErrNone
	}
	refs := map[string]HostRef{}
	if s.Hosts != nil {
		for _, host := range s.Hosts(ctx) {
			refs[host.ID] = host
		}
	}
	if item.SourceMachine == s.machine() {
		var wg sync.WaitGroup
		for _, current := range item.Hosts {
			if current.State != StateStaged && current.State != StateWaiting && current.State != StateUnknown && current.State != StateOffline {
				continue
			}
			host, ok := refs[current.HostID]
			if !ok {
				continue
			}
			wg.Add(1)
			go func(host HostRef) {
				defer wg.Done()
				_, _ = s.run(ctx, host, linuxCancel, windowsCancel)
			}(host)
		}
		wg.Wait()
	}
	if err := s.save(ctx, nil); err != nil {
		return View{}, err
	}
	return s.view(nil), nil
}
