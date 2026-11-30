package security

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// Notifier delivers high-severity events through the panel's channels. key
// names the alert (one per security event, so a repeat updates it and the
// alert closes with the event); hostID is the host it is about, if any.
type Notifier func(level, key, hostID, title, text string)

// EventAlertKey is the alert key of a security event.
func EventAlertKey(id string) string { return "event:" + id }

// alertQuiet is how long an open event may go without a new occurrence before
// its alert in the alert center closes; the event itself stays open in the
// security center until it is handled (inspection B5-01).
const alertQuiet = 24 * time.Hour

// AlertStillFiring reports, for the alert reconciler, whether the alert with
// this key should stay open: only alerts of open security events that
// happened again within alertQuiet. Older title-keyed alerts and the weekly
// report close.
func (s *Service) AlertStillFiring(ctx context.Context) (func(key string) bool, error) {
	open := map[string]bool{}
	cutoff := s.now().Add(-alertQuiet)
	for offset := 0; ; offset += 500 {
		items, _, err := s.Store.List(ctx, Filter{Status: string(Open), Limit: 500, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if item.LastSeen.After(cutoff) {
				open[EventAlertKey(item.ID)] = true
			}
		}
		if len(items) < 500 {
			break
		}
	}
	return func(key string) bool { return open[key] }, nil
}

type Service struct {
	Store  *Store
	Notify Notifier
	// ChangeWindow keeps a host's alerts quiet while an operation restarts
	// things on it (started) and lets them speak again after (finished).
	ChangeWindow func(hostID, operation string, started bool)
	// IntegrityChanged hears the changes an integrity check found for the
	// first time, and when the previous check ran (log audit LA4).
	IntegrityChanged func(ctx context.Context, hostID string, changes []IntegrityChange, since time.Time)
	Now              func() time.Time
	// Runner and Hosts connect the engine to managed hosts; without them
	// the Security Center still records panel events.
	Runner Runner
	Hosts  func(context.Context) []HostRef
	// Tasks records every operation in the shared Task Center.
	Tasks *taskcenter.Service
	// Agent and AgentRelease connect the one-click Agent upgrade to the
	// Agent registry and to the Agent binaries of the running release.
	Agent        func(context.Context, string) (AgentInfo, error)
	AgentRelease func() AgentRelease
	// WindowsUpgrade asks a Windows Agent to upgrade itself to the binary
	// with this SHA-256 (an Agent "agent"/"upgrade" operation).
	WindowsUpgrade func(ctx context.Context, hostID, sha string) error
	// WindowsRunner runs a panel-built PowerShell script on a Windows Agent
	// (the Windows security check).
	WindowsRunner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, error)
	// HostTimed reports a firewall change the host timed itself (confirm
	// from a new session, or the host restores it within 2 minutes), so it
	// shows with the other trials (design O1). kept is false when the host
	// put the previous rules back.
	HostTimed func(ctx context.Context, hostID, object string, kept bool, reason, reasonEN string)

	mu         sync.Mutex
	whitelist  []WhitelistEntry
	loaded     bool
	failures   map[string][]time.Time // recent panel login failures per IP
	engine     *engineState
	batchState *batchRuntime

	exceptionMu sync.Mutex
	exceptions  *exceptionState
}

func NewService(store *Store, notify Notifier) *Service {
	return &Service{Store: store, Notify: notify, Now: time.Now, failures: map[string][]time.Time{}}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func newID() string {
	buffer := make([]byte, 12)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

// Record stores a finding. A whitelisted finding is dropped; a repeat of an
// open finding (same fingerprint) bumps its count and can raise severity.
// It returns the stored event and whether it is new.
func (s *Service) Record(ctx context.Context, event Event) (Event, bool, error) {
	if s == nil || s.Store == nil {
		return Event{}, false, ErrInvalid
	}
	if event.Rule == "" || event.Title == "" || !validSeverity(event.Severity) {
		return Event{}, false, ErrInvalid
	}
	if event.Category == "" {
		event.Category = CategorySystem
	}
	if event.Fingerprint == "" {
		event.Fingerprint = strings.Join([]string{event.Rule, event.HostID, event.SourceIP, event.Username}, "|")
	}
	if s.Whitelisted(ctx, event) || s.excepted(ctx, event.Fingerprint) {
		return Event{}, false, nil
	}
	now := s.now()
	if event.LastSeen.IsZero() {
		event.LastSeen = now
	}
	existing, found, err := s.Store.OpenByFingerprint(ctx, event.Fingerprint)
	if err != nil {
		return Event{}, false, err
	}
	if found {
		raised := event.Severity.rank() > existing.Severity.rank()
		existing.Count += max(event.Count, 1)
		existing.LastSeen = event.LastSeen
		if raised {
			existing.Severity = event.Severity
		}
		existing.Title, existing.Detail = event.Title, event.Detail
		if event.UserAgent != "" {
			existing.UserAgent = event.UserAgent
		}
		if event.DeviceID != "" {
			existing.DeviceID = event.DeviceID
		}
		if event.Username != "" {
			existing.Username = event.Username
		}
		if len(event.Evidence) > 0 {
			existing.Evidence = event.Evidence
		}
		if err := s.Store.Touch(ctx, existing); err != nil {
			return Event{}, false, err
		}
		if raised {
			s.alert(ctx, existing)
		}
		return existing, false, nil
	}
	event.ID = newID()
	event.Status = Open
	event.Count = max(event.Count, 1)
	if event.FirstSeen.IsZero() {
		event.FirstSeen = event.LastSeen
	}
	if err := s.Store.Insert(ctx, event); err != nil {
		return Event{}, false, err
	}
	s.alert(ctx, event)
	return event, true, nil
}

// alert pushes high and critical events to the notification channels.
func (s *Service) alert(ctx context.Context, event Event) {
	if s.Notify == nil || event.Severity.rank() < High.rank() {
		return
	}
	level := "warning"
	if event.Severity == Critical {
		level = "critical"
	}
	lines := []string{event.Detail}
	if event.HostID != "" {
		lines = append(lines, "主机 Host: "+s.hostName(ctx, event.HostID))
	}
	if event.SourceIP != "" {
		lines = append(lines, "来源 IP Source: "+event.SourceIP)
	}
	if event.Username != "" {
		lines = append(lines, "账号 Account: "+event.Username)
	}
	title := "安全中心：" + event.Title
	if event.HostID != "" {
		title += " · " + s.hostName(ctx, event.HostID)
	}
	s.Notify(level, EventAlertKey(event.ID), event.HostID, title, strings.Join(lines, "\n"))
}

func (s *Service) Get(ctx context.Context, id string) (Event, error) { return s.Store.Get(ctx, id) }

func (s *Service) List(ctx context.Context, filter Filter) ([]Event, int, error) {
	items, total, err := s.Store.List(ctx, filter)
	for index := range items {
		if items[index].Status == Open {
			items[index].Tier = tierOf(items[index], s.now())
		}
	}
	return items, total, err
}

// SetStatus changes an event's status. Ignoring with days > 0 also accepts
// the finding for that many days (an exception); any other change ends an
// exception made from the same finding.
func (s *Service) SetStatus(ctx context.Context, id string, status Status, by, note string, days int) (Event, error) {
	if status != Open && status != Resolved && status != Ignored {
		return Event{}, ErrInvalid
	}
	if len(note) > 500 || days < 0 || days > MaxExceptionDays || (days > 0 && status != Ignored) {
		return Event{}, ErrInvalid
	}
	event, err := s.Store.Get(ctx, id)
	if err != nil {
		return Event{}, err
	}
	if err := s.Store.SetStatus(ctx, id, status, by, note, s.now()); err != nil {
		return Event{}, err
	}
	if days > 0 {
		if err := s.addException(ctx, event, days, by, note); err != nil {
			return Event{}, err
		}
	} else if _, err := s.dropException(ctx, event.Fingerprint); err != nil {
		log.Printf("security: end exception: %v", err)
	}
	return s.Store.Get(ctx, id)
}

// ---- whitelist ----

func (s *Service) loadWhitelist(ctx context.Context) []WhitelistEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		entries, err := s.Store.Whitelist(ctx)
		if err != nil {
			log.Printf("security: load whitelist: %v", err)
			return nil
		}
		s.whitelist, s.loaded = entries, true
	}
	return s.whitelist
}

func (s *Service) Whitelist(ctx context.Context) ([]WhitelistEntry, error) {
	return s.Store.Whitelist(ctx)
}

func validWhitelist(entry WhitelistEntry) bool {
	value := strings.TrimSpace(entry.Value)
	if value == "" || len(value) > 512 || len(entry.Note) > 300 || strings.ContainsAny(value, "\x00\n\r") {
		return false
	}
	switch entry.Kind {
	case WhitelistIP:
		if strings.Contains(value, "/") {
			_, _, err := net.ParseCIDR(value)
			return err == nil
		}
		return net.ParseIP(value) != nil
	case WhitelistPath:
		return strings.HasPrefix(value, "/")
	case WhitelistHash:
		if len(value) != 64 {
			return false
		}
		_, err := hex.DecodeString(value)
		return err == nil
	case WhitelistDevice, WhitelistRule, WhitelistProcess, WhitelistUser:
		return true
	}
	return false
}

func (s *Service) AddWhitelist(ctx context.Context, entry WhitelistEntry) (WhitelistEntry, error) {
	entry.Value = strings.TrimSpace(entry.Value)
	entry.Kind = strings.TrimSpace(entry.Kind)
	if entry.Kind == WhitelistHash {
		entry.Value = strings.ToLower(entry.Value)
	}
	if !validWhitelist(entry) {
		return WhitelistEntry{}, ErrInvalid
	}
	entry.ID, entry.CreatedAt = newID(), s.now()
	if err := s.Store.AddWhitelist(ctx, entry); err != nil {
		return WhitelistEntry{}, err
	}
	s.mu.Lock()
	s.loaded = false
	s.mu.Unlock()
	s.syncFail2banWhitelist(ctx, entry, true)
	return entry, nil
}

func (s *Service) DeleteWhitelist(ctx context.Context, id string) error {
	var removed WhitelistEntry
	for _, entry := range s.loadWhitelist(ctx) {
		if entry.ID == id {
			removed = entry
		}
	}
	if err := s.Store.DeleteWhitelist(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	s.loaded = false
	s.mu.Unlock()
	s.syncFail2banWhitelist(ctx, removed, false)
	return nil
}

// Whitelisted reports whether any whitelist entry covers the event.
func (s *Service) Whitelisted(ctx context.Context, event Event) bool {
	for _, entry := range s.loadWhitelist(ctx) {
		if entry.HostID != "" && entry.HostID != event.HostID {
			continue
		}
		if matchesWhitelist(entry, event) {
			return true
		}
	}
	return false
}

func matchesWhitelist(entry WhitelistEntry, event Event) bool {
	switch entry.Kind {
	case WhitelistIP:
		return ipMatches(entry.Value, event.SourceIP)
	case WhitelistDevice:
		return event.DeviceID != "" && entry.Value == event.DeviceID
	case WhitelistRule:
		return entry.Value == event.Rule
	case WhitelistUser:
		return event.Username != "" && entry.Value == event.Username
	case WhitelistPath:
		path := event.Evidence["path"]
		return path != "" && (path == entry.Value || strings.HasPrefix(path, strings.TrimSuffix(entry.Value, "/")+"/"))
	case WhitelistHash:
		return event.Evidence["sha256"] != "" && strings.EqualFold(entry.Value, event.Evidence["sha256"])
	case WhitelistProcess:
		return event.Evidence["process"] != "" && entry.Value == event.Evidence["process"]
	}
	return false
}

func ipMatches(rule, address string) bool {
	ip := net.ParseIP(strings.TrimSpace(address))
	if ip == nil {
		return false
	}
	if strings.Contains(rule, "/") {
		_, network, err := net.ParseCIDR(rule)
		return err == nil && network.Contains(ip)
	}
	other := net.ParseIP(rule)
	return other != nil && other.Equal(ip)
}

// IPWhitelisted is used by blocking actions: a whitelisted address is never
// blocked.
func (s *Service) IPWhitelisted(ctx context.Context, hostID, address string) bool {
	for _, entry := range s.loadWhitelist(ctx) {
		if entry.Kind == WhitelistIP && (entry.HostID == "" || entry.HostID == hostID) && ipMatches(entry.Value, address) {
			return true
		}
	}
	return false
}

// ---- panel logins ----

const loginFailureWindow = 15 * time.Minute

// recentFailures records (when failed) and returns failures from the address
// inside the window.
func (s *Service) recentFailures(ip string, at time.Time, add bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.failures[ip][:0]
	for _, t := range s.failures[ip] {
		if at.Sub(t) < loginFailureWindow {
			kept = append(kept, t)
		}
	}
	if add {
		kept = append(kept, at)
	}
	if len(kept) == 0 {
		delete(s.failures, ip)
	} else {
		s.failures[ip] = kept
	}
	// Keep the map bounded under a spray from many addresses.
	if len(s.failures) > 10000 {
		for key := range s.failures {
			delete(s.failures, key)
			if len(s.failures) <= 5000 {
				break
			}
		}
	}
	return len(kept)
}

func loginEvidence(o LoginObservation) map[string]string {
	evidence := map[string]string{}
	if o.Reason != "" {
		evidence["reason"] = o.Reason
	}
	if o.DeviceID != "" {
		evidence["device"] = o.DeviceID
	}
	if browser := BrowserName(o.UserAgent); browser != "" {
		evidence["browser"] = browser
	}
	return evidence
}

// ObserveLogin turns one panel login attempt into security events:
// repeated failures from an address (brute force), a success right after
// failures, an account lock, and a login from a new device or address.
func (s *Service) ObserveLogin(ctx context.Context, o LoginObservation) {
	if s == nil || s.Store == nil {
		return
	}
	if o.At.IsZero() {
		o.At = s.now()
	}
	o.Username = clip(o.Username, 120)
	o.UserAgent = clip(o.UserAgent, 400)
	o.DeviceID = clip(o.DeviceID, 64)
	record := func(event Event) {
		event.Category, event.SourceIP, event.UserAgent, event.DeviceID, event.Username = CategoryLogin, o.IP, o.UserAgent, o.DeviceID, o.Username
		event.Evidence, event.LastSeen = loginEvidence(o), o.At
		if _, _, err := s.Record(ctx, event); err != nil {
			log.Printf("security: record login event: %v", err)
		}
	}
	if !o.Success {
		count := s.recentFailures(o.IP, o.At, true)
		switch o.Reason {
		case "locked":
			record(Event{Rule: "panel.account_locked", Severity: High, Fingerprint: "panel.account_locked|" + o.Username,
				Title: "面板账号因多次失败被锁定", Detail: fmt.Sprintf("账号 %s 连续登录失败已被临时锁定，最近来源 %s。", o.Username, o.IP)})
		case "denied":
			record(Event{Rule: "panel.address_denied", Severity: Medium, Fingerprint: "panel.address_denied|" + o.IP,
				Title: "不在允许范围内的地址尝试登录", Detail: fmt.Sprintf("%s 尝试登录面板（账号 %s），但该地址不在允许登录的范围内。", o.IP, o.Username)})
		}
		severity, title := Low, "面板登录失败"
		switch {
		case count >= 20:
			severity, title = Critical, "面板遭受密码暴力破解"
		case count >= 8:
			severity, title = High, "面板疑似密码暴力破解"
		case count >= 3:
			severity, title = Medium, "面板多次登录失败"
		}
		record(Event{Rule: "panel.login_failed", Severity: severity, Fingerprint: "panel.login_failed|" + o.IP,
			Title: title, Detail: fmt.Sprintf("%s 在 15 分钟内登录失败 %d 次，最近尝试的账号：%s。", o.IP, count, o.Username)})
		return
	}
	if failures := s.recentFailures(o.IP, o.At, false); failures >= 3 {
		record(Event{Rule: "panel.login_after_failures", Severity: High, Fingerprint: "panel.login_after_failures|" + o.IP + "|" + o.Username,
			Title: "多次失败后登录成功", Detail: fmt.Sprintf("%s 在失败 %d 次后成功登录账号 %s。如果不是你本人，请立即修改密码并封禁该地址。", o.IP, failures, o.Username)})
	}
	if o.UserID == "" {
		return
	}
	device := o.DeviceID
	if device == "" {
		device = "ua:" + BrowserName(o.UserAgent)
	}
	knownDevice, knownIP, anyBefore, err := s.Store.SeenDevice(ctx, KnownDevice{UserID: o.UserID, DeviceID: device, IP: o.IP, UserAgent: o.UserAgent, LastSeen: o.At})
	if err != nil {
		log.Printf("security: known devices: %v", err)
		return
	}
	if !anyBefore {
		return // first login ever: nothing to compare with
	}
	switch {
	case !knownDevice && !knownIP:
		record(Event{Rule: "panel.new_device_and_ip", Severity: Medium, Fingerprint: "panel.new_device_and_ip|" + o.UserID + "|" + device + "|" + o.IP,
			Title: "新设备、新地址登录", Detail: fmt.Sprintf("账号 %s 从从未用过的浏览器和地址 %s 登录（%s）。", o.Username, o.IP, BrowserName(o.UserAgent))})
	case !knownDevice:
		record(Event{Rule: "panel.new_device", Severity: Low, Fingerprint: "panel.new_device|" + o.UserID + "|" + device,
			Title: "新设备登录", Detail: fmt.Sprintf("账号 %s 从一个新的浏览器登录（%s，地址 %s）。", o.Username, BrowserName(o.UserAgent), o.IP)})
	case !knownIP:
		record(Event{Rule: "panel.new_ip", Severity: Info, Fingerprint: "panel.new_ip|" + o.UserID + "|" + o.IP,
			Title: "新地址登录", Detail: fmt.Sprintf("账号 %s 从新地址 %s 登录。", o.Username, o.IP)})
	}
}

func clip(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		// Cut on a character boundary: half a Chinese character is invalid
		// UTF-8, which PostgreSQL refuses to store.
		for limit > 0 && !utf8.RuneStart(value[limit]) {
			limit--
		}
		return value[:limit]
	}
	return value
}

// BrowserName gives a short readable name for a User-Agent.
func BrowserName(ua string) string {
	if ua == "" {
		return ""
	}
	lower := strings.ToLower(ua)
	browser := "其他客户端"
	for _, item := range []struct{ token, name string }{
		{"edg/", "Edge"}, {"opr/", "Opera"}, {"firefox/", "Firefox"}, {"chrome/", "Chrome"}, {"safari/", "Safari"},
		{"curl/", "curl"}, {"python", "Python 脚本"}, {"go-http-client", "Go 程序"}, {"wget", "wget"},
	} {
		if strings.Contains(lower, item.token) {
			browser = item.name
			break
		}
	}
	system := ""
	for _, item := range []struct{ token, name string }{
		{"windows", "Windows"}, {"android", "Android"}, {"iphone", "iOS"}, {"ipad", "iPadOS"}, {"mac os", "macOS"}, {"linux", "Linux"},
	} {
		if strings.Contains(lower, item.token) {
			system = item.name
			break
		}
	}
	if system == "" {
		return browser
	}
	return browser + " / " + system
}

// ---- overview ----

type HostScore struct {
	HostID   string         `json:"hostId"`
	Score    int            `json:"score"`
	Open     int            `json:"open"`
	Severity map[string]int `json:"severity"`
	Must     int            `json:"must"`
}

type Overview struct {
	// Score covers checked hosts and panel events only; Unchecked counts the
	// hosts with no result yet, which are never treated as safe.
	States     map[string]int `json:"states"`
	Postures   []HostPosture  `json:"postures"`
	Score      int            `json:"score"`
	Open       int            `json:"open"`
	Severity   map[string]int `json:"severity"`
	Categories map[string]int `json:"categories"`
	Hosts      []HostScore    `json:"hosts"`
	TopSources []SourceCount  `json:"topSources"`
	Last24h    int            `json:"last24h"`
	// Open is Must plus Advice; Records happened and need nothing (tier.go).
	Must    int `json:"must"`
	Advice  int `json:"advice"`
	Records int `json:"records"`
}

type SourceCount struct {
	IP    string `json:"ip"`
	Count int    `json:"count"`
}

// scoreOf turns open event counts per severity into a 0–100 score. Each
// severity's deduction approaches its cap without reaching it, so a pile of
// similar findings (one event per advisory) cannot outweigh a critical one
// or pin every host at 0, yet every fixed finding still raises the score:
// the first finding costs "each", later ones a shrinking share of the rest.
func scoreOf(severity map[string]int) int {
	return int(math.Round(scoreValue(severity)))
}

func scoreValue(severity map[string]int) float64 {
	weights := map[string]float64{}
	for key, n := range severity {
		weights[key] = float64(n)
	}
	return scoreWeights(weights)
}

func scoreWeights(weights map[string]float64) float64 {
	score := 100.0
	for _, rule := range []struct {
		severity  Severity
		each, cap float64
	}{{Critical, 30, 60}, {High, 15, 40}, {Medium, 5, 20}, {Low, 1, 5}} {
		n := weights[string(rule.severity)]
		k := rule.cap/rule.each - 1
		score -= rule.cap * n / (n + k)
	}
	return max(score, 0)
}

// overallScore weighs the weakest place most, so one bad host is not hidden
// by healthy ones, while fixes on any other checked host still show.
func overallScore(scores []float64) int {
	if len(scores) == 0 {
		return 100
	}
	weakest, sum := 100.0, 0.0
	for _, score := range scores {
		weakest = min(weakest, score)
		sum += score
	}
	return int(math.Round(0.6*weakest + 0.4*sum/float64(len(scores))))
}

func (s *Service) Overview(ctx context.Context) (Overview, error) {
	events, err := s.Store.OpenEvents(ctx)
	if err != nil {
		return Overview{}, err
	}
	overview := Overview{Severity: map[string]int{}, Categories: map[string]int{}, Hosts: []HostScore{}, TopSources: []SourceCount{}}
	hosts := map[string]*HostScore{}
	tallies := map[string]*tally{}
	sources := map[string]int{}
	since := s.now().Add(-24 * time.Hour)
	var known map[string]bool
	if s.Hosts != nil {
		known = map[string]bool{}
		for _, host := range s.Hosts(ctx) {
			known[host.ID] = true
		}
	}
	for _, event := range events {
		// Events stay for the record when a host is removed; nothing can act on them.
		if known != nil && event.HostID != "" && !known[event.HostID] {
			continue
		}
		if event.LastSeen.After(since) {
			overview.Last24h++
		}
		key := event.HostID
		if key == "" {
			key = "panel"
		}
		host := hosts[key]
		if host == nil {
			host = &HostScore{HostID: key, Score: 100, Severity: map[string]int{}}
			hosts[key], tallies[key] = host, newTally()
		}
		switch tallies[key].add(event, s.now()) {
		case TierRecord:
			overview.Records++
		case TierMust:
			overview.Must++
			overview.Categories[event.Category]++
			overview.Severity[string(event.Severity)]++
		default:
			overview.Advice++
			overview.Categories[event.Category]++
			overview.Severity[string(event.Severity)]++
		}
		if event.SourceIP != "" {
			sources[event.SourceIP] += event.Count
		}
	}
	scores := map[string]float64{}
	for key, host := range hosts {
		counts := tallies[key]
		host.Open, host.Must, host.Severity = counts.Open, counts.Must, counts.Severity
		host.Score, scores[key] = counts.rounded(), counts.score()
	}
	overview.Open = overview.Must + overview.Advice
	overview.States = map[string]int{}
	postures, err := s.Postures(ctx)
	if err != nil {
		return Overview{}, err
	}
	overview.Postures = postures
	for _, posture := range postures {
		overview.States[posture.State]++
		// A checked host with nothing open counts as 100; unchecked hosts
		// are never treated as safe and stay out of the score.
		if _, seen := scores[posture.HostID]; !seen && posture.Score != nil {
			scores[posture.HostID] = 100
		}
	}
	values := make([]float64, 0, len(scores))
	for _, score := range scores {
		values = append(values, score)
	}
	overview.Score = overallScore(values)
	for _, host := range hosts {
		if host.Open == 0 {
			continue
		}
		overview.Hosts = append(overview.Hosts, *host)
	}
	sort.Slice(overview.Hosts, func(i, j int) bool { return overview.Hosts[i].Score < overview.Hosts[j].Score })
	for ip, count := range sources {
		overview.TopSources = append(overview.TopSources, SourceCount{IP: ip, Count: count})
	}
	sort.Slice(overview.TopSources, func(i, j int) bool { return overview.TopSources[i].Count > overview.TopSources[j].Count })
	if len(overview.TopSources) > 10 {
		overview.TopSources = overview.TopSources[:10]
	}
	return overview, nil
}

// closeOldRecords closes the records nobody looked at for recordKeep.
func (s *Service) closeOldRecords(ctx context.Context) error {
	events, err := s.Store.OpenEvents(ctx)
	if err != nil {
		return err
	}
	for _, event := range events {
		if tierOf(event, s.now()) != TierRecord || s.now().Sub(event.LastSeen) < recordKeep {
			continue
		}
		if err := s.Store.SetStatus(ctx, event.ID, Resolved, "system", "已发生的记录，30 天没有再出现 / a record that did not repeat for 30 days", s.now()); err != nil {
			return err
		}
	}
	return nil
}

// StartMaintenance prunes closed events older than 90 days once a day.
func (s *Service) StartMaintenance(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			if err := s.Store.Prune(ctx, s.now().Add(-90*24*time.Hour)); err != nil {
				log.Printf("security: prune: %v", err)
			}
			if err := s.closeOldRecords(ctx); err != nil {
				log.Printf("security: close records: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
