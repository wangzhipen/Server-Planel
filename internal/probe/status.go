package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// A status page is a read-only public view of chosen checks: their current
// state, availability, 90 days of daily bars and recent incidents. It is
// reached by an unguessable token and shows the targets only when asked.
type StatusPage struct {
	ID          string   `json:"id"`
	Token       string   `json:"token"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Checks      []string `json:"checks"`
	ShowTargets bool     `json:"showTargets"`
	Enabled     bool     `json:"enabled"`
	// Domain is a custom host name that serves this page at its root
	// (status.example.com), pointed at the panel or a proxy in front of it.
	Domain string `json:"domain,omitempty"`
	// Notices are announcements on the page: an incident being worked on,
	// planned maintenance, or news.
	Notices   []Notice  `json:"notices,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Notice is one announcement on a status page.
type Notice struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	// Level: incident, maintenance or info.
	Level     string    `json:"level"`
	Resolved  bool      `json:"resolved"`
	At        time.Time `json:"at"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// normalizeNotices checks the announcements and keeps each one's first
// time; a notice is dated when it first appears.
func normalizeNotices(items, previous []Notice, now time.Time) ([]Notice, error) {
	if len(items) > 20 {
		return nil, fmt.Errorf("%w: at most 20 notices", ErrInvalid)
	}
	known := map[string]Notice{}
	for _, item := range previous {
		known[item.ID] = item
	}
	out := []Notice{}
	for _, item := range items {
		item.Title, item.Text = strings.TrimSpace(item.Title), strings.TrimSpace(item.Text)
		if item.Title == "" || len([]rune(item.Title)) > 120 || len([]rune(item.Text)) > 2000 {
			return nil, fmt.Errorf("%w: a notice needs a title of up to 120 characters", ErrInvalid)
		}
		switch item.Level {
		case "incident", "maintenance", "info":
		default:
			item.Level = "info"
		}
		if old, ok := known[item.ID]; ok && item.ID != "" {
			item.At = old.At
			item.UpdatedAt = old.UpdatedAt
			if old.Title != item.Title || old.Text != item.Text || old.Level != item.Level || old.Resolved != item.Resolved {
				item.UpdatedAt = now
			}
		} else {
			item.ID, item.At, item.UpdatedAt = "n-"+newToken()[:12], now, now
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

var statusTokenPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func newToken() string {
	buffer := make([]byte, 16)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func (s *Store) ensureStatusTable(ctx context.Context) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS probe_status_pages (id TEXT PRIMARY KEY, token TEXT NOT NULL, data TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS probe_status_pages_token ON probe_status_pages (token)`,
	} {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SaveStatusPage(ctx context.Context, page StatusPage) error {
	data, err := json.Marshal(page)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO probe_status_pages (id,token,data) VALUES (?,?,?) ON CONFLICT (id) DO UPDATE SET token=excluded.token, data=excluded.data`, page.ID, page.Token, string(data))
	return err
}

func (s *Store) StatusPages(ctx context.Context) ([]StatusPage, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM probe_status_pages ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pages := []StatusPage{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var page StatusPage
		if json.Unmarshal([]byte(data), &page) == nil {
			pages = append(pages, page)
		}
	}
	sort.Slice(pages, func(i, j int) bool { return pages[i].CreatedAt.Before(pages[j].CreatedAt) })
	return pages, rows.Err()
}

func (s *Store) statusPage(ctx context.Context, column, value string) (StatusPage, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM probe_status_pages WHERE `+column+`=?`, value).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return StatusPage{}, ErrNotFound
	}
	if err != nil {
		return StatusPage{}, err
	}
	var page StatusPage
	return page, json.Unmarshal([]byte(data), &page)
}

func (s *Store) DeleteStatusPage(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM probe_status_pages WHERE id=?`, id)
	return err
}

// DailyAvailability is the share of successful runs per local day since a
// time (days without runs are absent).
func (s *Store) DailyAvailability(ctx context.Context, checkID string, since time.Time) (map[string][2]int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT hour,total,ok FROM probe_hourly WHERE check_id=? AND node=? AND hour>=?`, checkID, RunNode, formatTime(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := map[string][2]int{}
	for rows.Next() {
		var hour string
		var total, ok int
		if err := rows.Scan(&hour, &total, &ok); err != nil {
			return nil, err
		}
		day := parseTime(hour).Local().Format("2006-01-02")
		counts := days[day]
		days[day] = [2]int{counts[0] + total, counts[1] + ok}
	}
	return days, rows.Err()
}

// StatusPages lists the pages for the probe page.
func (s *Service) StatusPages(ctx context.Context) ([]StatusPage, error) {
	if err := s.Store.ensureStatusTable(ctx); err != nil {
		return nil, err
	}
	return s.Store.StatusPages(ctx)
}

// SaveStatusPage creates or updates a page; rotate issues a new link (the
// old one stops working).
func (s *Service) SaveStatusPage(ctx context.Context, page StatusPage, rotate bool) (StatusPage, error) {
	if err := s.Store.ensureStatusTable(ctx); err != nil {
		return StatusPage{}, err
	}
	page.Title = strings.TrimSpace(page.Title)
	page.Description = strings.TrimSpace(page.Description)
	if page.Title == "" || len([]rune(page.Title)) > 80 || len([]rune(page.Description)) > 500 {
		return StatusPage{}, fmt.Errorf("%w: a title of up to 80 characters is required", ErrInvalid)
	}
	if len(page.Checks) == 0 || len(page.Checks) > 50 {
		return StatusPage{}, fmt.Errorf("%w: choose 1 to 50 checks", ErrInvalid)
	}
	seen := map[string]bool{}
	checks := []string{}
	for _, id := range page.Checks {
		if seen[id] {
			continue
		}
		if _, err := s.Store.Check(ctx, id); err != nil {
			return StatusPage{}, fmt.Errorf("%w: unknown check %s", ErrInvalid, id)
		}
		seen[id] = true
		checks = append(checks, id)
	}
	page.Checks = checks
	domain, err := s.checkStatusDomain(ctx, page.ID, page.Domain)
	if err != nil {
		return StatusPage{}, err
	}
	page.Domain = domain
	now := s.now()
	var previous []Notice
	if page.ID != "" {
		if old, err := s.Store.statusPage(ctx, "id", page.ID); err == nil {
			previous = old.Notices
		}
	}
	// Without notices in the request the page keeps the ones it has.
	if page.Notices == nil {
		page.Notices = previous
	} else {
		notices, err := normalizeNotices(page.Notices, previous, now)
		if err != nil {
			return StatusPage{}, err
		}
		page.Notices = notices
	}
	if page.ID == "" {
		page.ID, page.Token, page.CreatedAt = "sp-"+newToken()[:16], newToken(), now
	} else {
		previous, err := s.Store.statusPage(ctx, "id", page.ID)
		if err != nil {
			return StatusPage{}, err
		}
		page.Token, page.CreatedAt = previous.Token, previous.CreatedAt
		if rotate {
			page.Token = newToken()
		}
	}
	page.UpdatedAt = now
	if err := s.Store.SaveStatusPage(ctx, page); err != nil {
		return StatusPage{}, err
	}
	statusCache.forget()
	statusDomains.forget()
	return page, nil
}

func (s *Service) DeleteStatusPage(ctx context.Context, id string) error {
	if err := s.Store.ensureStatusTable(ctx); err != nil {
		return err
	}
	if _, err := s.Store.statusPage(ctx, "id", id); err != nil {
		return err
	}
	statusDomains.forget()
	statusCache.forget()
	return s.Store.DeleteStatusPage(ctx, id)
}

// StatusView is what a public status page shows.
type StatusView struct {
	Title       string
	Description string
	Overall     string // ok | degraded | down
	Updated     time.Time
	Checks      []StatusCheck
	Incidents   []StatusIncident
	// Active notices are open; Notices are the resolved ones of 30 days.
	Active  []Notice
	Notices []Notice
}

type StatusCheck struct {
	Name     string
	Target   string
	Kind     string
	State    string // up | down | slow | maintenance | paused | unknown
	Uptime24 float64
	Uptime30 float64
	Uptime90 float64
	Days     []StatusDay
}

type StatusDay struct {
	Date         string
	Availability float64 // -1 = no data
}

type StatusIncident struct {
	Check    string
	Kind     string
	Started  time.Time
	Resolved *time.Time
}

// statusCache keeps rendered views for 30 seconds: the page is public and
// should not cost a query storm when it is refreshed or shared.
type statusCacheStore struct {
	sync.Mutex
	views map[string]statusCached
}

var statusCache = &statusCacheStore{views: map[string]statusCached{}}

type statusCached struct {
	view StatusView
	at   time.Time
}

func (c *statusCacheStore) forget() {
	c.Lock()
	c.views = map[string]statusCached{}
	c.Unlock()
}

// PublicStatus builds the view for a token; disabled and unknown pages are
// ErrNotFound alike.
func (s *Service) PublicStatus(ctx context.Context, token string) (StatusView, error) {
	if !statusTokenPattern.MatchString(token) {
		return StatusView{}, ErrNotFound
	}
	statusCache.Lock()
	cached, ok := statusCache.views[token]
	statusCache.Unlock()
	if ok && time.Since(cached.at) < 30*time.Second {
		return cached.view, nil
	}
	if err := s.Store.ensureStatusTable(ctx); err != nil {
		return StatusView{}, err
	}
	page, err := s.Store.statusPage(ctx, "token", token)
	if err != nil || !page.Enabled {
		return StatusView{}, ErrNotFound
	}
	now := s.now()
	view := StatusView{Title: page.Title, Description: page.Description, Overall: "ok", Updated: now, Checks: []StatusCheck{}, Incidents: []StatusIncident{}, Active: []Notice{}, Notices: []Notice{}}
	for _, notice := range page.Notices {
		switch {
		case !notice.Resolved:
			view.Active = append(view.Active, notice)
		case now.Sub(notice.UpdatedAt) <= 30*24*time.Hour:
			view.Notices = append(view.Notices, notice)
		}
	}
	names := map[string]string{}
	for _, id := range page.Checks {
		check, err := s.Store.Check(ctx, id)
		if err != nil {
			continue
		}
		names[id] = check.Name
		item := StatusCheck{Name: check.Name, Kind: kindName(check.Spec.Kind), State: check.State}
		if page.ShowTargets {
			item.Target = check.Spec.Target
		}
		switch {
		case !check.Enabled:
			item.State = "paused"
		case inMaintenance(check.Maintenance, now):
			item.State = "maintenance"
		}
		switch {
		case item.State == "down":
			view.Overall = "down"
		case item.State == "slow" && view.Overall == "ok":
			view.Overall = "degraded"
		}
		item.Uptime24, _, _ = s.Store.Availability(ctx, id, now.Add(-24*time.Hour))
		item.Uptime30, _, _ = s.Store.Availability(ctx, id, now.Add(-30*24*time.Hour))
		item.Uptime90, _, _ = s.Store.Availability(ctx, id, now.Add(-90*24*time.Hour))
		daily, _ := s.Store.DailyAvailability(ctx, id, now.AddDate(0, 0, -89).Truncate(24*time.Hour))
		for offset := 89; offset >= 0; offset-- {
			day := now.AddDate(0, 0, -offset).Local().Format("2006-01-02")
			value := -1.0
			if counts, ok := daily[day]; ok && counts[0] > 0 {
				value = float64(counts[1]) * 100 / float64(counts[0])
			}
			item.Days = append(item.Days, StatusDay{Date: day, Availability: value})
		}
		view.Checks = append(view.Checks, item)
		incidents, _ := s.Store.Incidents(ctx, id, 20)
		for _, incident := range incidents {
			if incident.Kind != "down" && incident.Kind != "slow" || now.Sub(incident.StartedAt) > 30*24*time.Hour {
				continue
			}
			view.Incidents = append(view.Incidents, StatusIncident{Check: check.Name, Kind: incident.Kind, Started: incident.StartedAt, Resolved: incident.ResolvedAt})
		}
	}
	sort.Slice(view.Incidents, func(i, j int) bool { return view.Incidents[i].Started.After(view.Incidents[j].Started) })
	if len(view.Incidents) > 20 {
		view.Incidents = view.Incidents[:20]
	}
	statusCache.Lock()
	if len(statusCache.views) > 200 {
		statusCache.views = map[string]statusCached{}
	}
	statusCache.views[token] = statusCached{view: view, at: time.Now()}
	statusCache.Unlock()
	return view, nil
}

var statusTemplate = template.Must(template.New("status").Funcs(template.FuncMap{
	"pct": func(value float64) string {
		if value < 0 {
			return "—"
		}
		if value >= 99.995 {
			return "100%"
		}
		return fmt.Sprintf("%.2f%%", value)
	},
	"stateText": func(state string) string {
		return map[string]string{"up": "正常", "down": "故障", "slow": "响应变慢", "maintenance": "维护中", "paused": "已暂停", "unknown": "等待检测"}[state]
	},
	"dayClass": func(value float64) string {
		switch {
		case value < 0:
			return "none"
		case value >= 99.9:
			return "good"
		case value >= 95:
			return "warn"
		}
		return "bad"
	},
	"dayTitle": func(day StatusDay) string {
		if day.Availability < 0 {
			return day.Date + " 无数据"
		}
		return fmt.Sprintf("%s 可用率 %.2f%%", day.Date, day.Availability)
	},
	"when": func(at time.Time) string { return at.Local().Format("2006-01-02 15:04") },
	"lasted": func(started time.Time, resolved *time.Time) string {
		end := time.Now()
		if resolved != nil {
			end = *resolved
		}
		minutes := int(end.Sub(started).Minutes())
		switch {
		case minutes < 60:
			return fmt.Sprintf("%d 分钟", max(minutes, 1))
		case minutes < 48*60:
			return fmt.Sprintf("%.1f 小时", float64(minutes)/60)
		}
		return fmt.Sprintf("%.1f 天", float64(minutes)/1440)
	},
	"kindText": func(kind string) string { return map[string]string{"down": "故障", "slow": "响应变慢"}[kind] },
	"noticeText": func(level string) string {
		return map[string]string{"incident": "故障处理中", "maintenance": "计划维护", "info": "公告"}[level]
	},
}).Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex">
<meta http-equiv="refresh" content="60"><title>{{.Title}}</title>
<style>
:root{--bg:#f3f1ec;--card:#fbfaf7;--text:#2b2a27;--muted:#76736b;--line:#e3dfd6;--good:#5b7f6a;--warn:#c99a3c;--bad:#c25450;--none:#d9d5cc}
@media (prefers-color-scheme:dark){:root{--bg:#1c1b19;--card:#252421;--text:#ece9e2;--muted:#9c988e;--line:#36342f;--none:#3a3833}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--text);font:15px/1.6 system-ui,-apple-system,"PingFang SC","Microsoft YaHei",sans-serif}
main{max-width:860px;margin:0 auto;padding:40px 16px}h1{font-size:26px;margin:0 0 6px}p.lead{color:var(--muted);margin:0 0 24px}
.banner{border-radius:14px;padding:16px 20px;margin-bottom:24px;font-weight:600;color:#fff}.banner.ok{background:var(--good)}.banner.degraded{background:var(--warn)}.banner.down{background:var(--bad)}
.card{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:18px 20px;margin-bottom:14px}
.row{display:flex;align-items:baseline;gap:12px;flex-wrap:wrap}.name{font-weight:600}.target{color:var(--muted);font-family:ui-monospace,monospace;font-size:13px;word-break:break-all}
.state{margin-left:auto;font-size:13px;padding:2px 10px;border-radius:999px;background:var(--none)}.state.up{background:var(--good);color:#fff}.state.down{background:var(--bad);color:#fff}.state.slow{background:var(--warn);color:#fff}
.bars{display:flex;gap:2px;margin:14px 0 6px;height:30px}.bars span{flex:1;border-radius:2px;background:var(--none)}.bars .good{background:var(--good)}.bars .warn{background:var(--warn)}.bars .bad{background:var(--bad)}
.meta{display:flex;justify-content:space-between;color:var(--muted);font-size:12px}.uptime{display:flex;gap:18px;font-size:13px;color:var(--muted);margin-top:8px}.uptime b{color:var(--text)}
.notice{border-left:4px solid var(--warn);background:var(--card);border-radius:10px;padding:12px 16px;margin-bottom:12px}.notice.incident{border-color:var(--bad)}.notice.info{border-color:var(--good)}.notice p{margin:4px 0 0;white-space:pre-wrap}.notice small{color:var(--muted)}
h2{font-size:17px;margin:32px 0 12px}.incident{padding:10px 0;border-top:1px solid var(--line);font-size:14px}.incident:first-child{border-top:0}.muted{color:var(--muted)}footer{margin-top:32px;color:var(--muted);font-size:12px;text-align:center}
</style></head><body><main>
<h1>{{.Title}}</h1>{{if .Description}}<p class="lead">{{.Description}}</p>{{else}}<p class="lead">服务运行状态</p>{{end}}
<div class="banner {{.Overall}}">{{if eq .Overall "ok"}}所有服务运行正常{{else if eq .Overall "degraded"}}部分服务响应变慢{{else}}部分服务出现故障{{end}}</div>
{{range .Active}}<div class="notice {{.Level}}"><b>{{noticeText .Level}} · {{.Title}}</b> <small>{{when .At}}{{if ne (when .UpdatedAt) (when .At)}} · 更新于 {{when .UpdatedAt}}{{end}}</small>{{if .Text}}<p>{{.Text}}</p>{{end}}</div>{{end}}
{{range .Checks}}<div class="card"><div class="row"><span class="name">{{.Name}}</span>{{if .Target}}<span class="target">{{.Target}}</span>{{end}}<span class="state {{.State}}">{{stateText .State}}</span></div>
<div class="bars">{{range .Days}}<span class="{{dayClass .Availability}}" title="{{dayTitle .}}"></span>{{end}}</div>
<div class="meta"><span>90 天前</span><span>今天</span></div>
<div class="uptime"><span>24 小时 <b>{{pct .Uptime24}}</b></span><span>30 天 <b>{{pct .Uptime30}}</b></span><span>90 天 <b>{{pct .Uptime90}}</b></span></div></div>{{end}}
<h2>近 30 天故障</h2><div class="card">{{if .Incidents}}{{range .Incidents}}<div class="incident"><b>{{.Check}}</b> · {{kindText .Kind}} · {{when .Started}} · 持续 {{lasted .Started .Resolved}}{{if not .Resolved}} · <span style="color:var(--bad)">进行中</span>{{end}}</div>{{end}}{{else}}<p class="muted" style="margin:0">近 30 天没有故障。</p>{{end}}</div>
{{if .Notices}}<h2>近 30 天公告</h2><div class="card">{{range .Notices}}<div class="incident"><b>{{.Title}}</b> · {{noticeText .Level}} · {{when .At}} · 已结束{{if .Text}}<div class="muted" style="white-space:pre-wrap">{{.Text}}</div>{{end}}</div>{{end}}</div>{{end}}
<footer>更新于 {{when .Updated}} · 每分钟自动刷新</footer>
</main></body></html>`))

// RenderStatus writes the public page for a token.
func (s *Service) RenderStatus(ctx context.Context, token string) ([]byte, error) {
	view, err := s.PublicStatus(ctx, token)
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	if err := statusTemplate.Execute(&buffer, view); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
