package security

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Web tamper protection. The host checks protected directories every minute
// (a systemd timer, or cron without systemd) and, depending on the mode,
// reports, restores or blocks changes; the panel collects the host's event
// log every 30 seconds and turns it into Security Center events.

//go:embed tamperhelper.sh
var tamperHelper string

const tamperHelperPath = workDir + "/tamper.sh"

type TamperSite struct {
	HostID    string    `json:"hostId"`
	Slug      string    `json:"slug"`
	Domain    string    `json:"domain"`
	Root      string    `json:"root"`
	Mode      string    `json:"mode"` // watch | restore | lock
	Excludes  []string  `json:"excludes"`
	Files     int       `json:"files"`
	Status    string    `json:"status"` // active | failed
	Message   string    `json:"message,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Live state from the host (filled by TamperStatus).
	LastCheck   string `json:"lastCheck,omitempty"`
	UnlockUntil string `json:"unlockUntil,omitempty"`
	SnapshotKB  int64  `json:"snapshotKb,omitempty"`
	Timer       string `json:"timer,omitempty"`
}

var DefaultTamperExcludes = []string{"uploads", "upload", "cache", "tmp", "temp", "logs", "log", "runtime", "storage", "sessions", "*.log"}

func ensureTamperSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS security_tamper (host_id TEXT NOT NULL, slug TEXT NOT NULL, domain TEXT NOT NULL DEFAULT '', root TEXT NOT NULL, mode TEXT NOT NULL, excludes TEXT NOT NULL DEFAULT '', files INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'active', message TEXT NOT NULL DEFAULT '', event_offset INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL, PRIMARY KEY(host_id, slug))`)
	return err
}

func (s *Store) TamperSites(ctx context.Context, hostID string) ([]TamperSite, error) {
	query, args := `SELECT host_id,slug,domain,root,mode,excludes,files,status,message,updated_at FROM security_tamper`, []any{}
	if hostID != "" {
		query, args = query+` WHERE host_id=?`, append(args, hostID)
	}
	rows, err := s.DB.QueryContext(ctx, query+` ORDER BY host_id, slug`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sites := []TamperSite{}
	for rows.Next() {
		var site TamperSite
		var excludes, updated string
		if err := rows.Scan(&site.HostID, &site.Slug, &site.Domain, &site.Root, &site.Mode, &excludes, &site.Files, &site.Status, &site.Message, &updated); err != nil {
			return nil, err
		}
		site.Excludes, site.UpdatedAt = splitNonEmpty(excludes), parseTime(updated)
		sites = append(sites, site)
	}
	return sites, rows.Err()
}

func splitNonEmpty(value string) []string {
	out := []string{}
	for _, item := range strings.Split(value, "\n") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// SaveTamperSite keeps the host's event offset: starting over would replay the
// whole log and raise alerts that were already dealt with.
func (s *Store) SaveTamperSite(ctx context.Context, site TamperSite) error {
	result, err := s.DB.ExecContext(ctx, `UPDATE security_tamper SET domain=?,root=?,mode=?,excludes=?,files=?,status=?,message=?,updated_at=? WHERE host_id=? AND slug=?`,
		site.Domain, site.Root, site.Mode, strings.Join(site.Excludes, "\n"), site.Files, site.Status, clip(site.Message, 500), formatTime(site.UpdatedAt), site.HostID, site.Slug)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err == nil && changed > 0 {
		return nil
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO security_tamper (host_id,slug,domain,root,mode,excludes,files,status,message,event_offset,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		site.HostID, site.Slug, site.Domain, site.Root, site.Mode, strings.Join(site.Excludes, "\n"), site.Files, site.Status, clip(site.Message, 500), s.tamperOffset(ctx, site.HostID), formatTime(site.UpdatedAt))
	return err
}

func (s *Store) DeleteTamperSite(ctx context.Context, hostID, slug string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM security_tamper WHERE host_id=? AND slug=?`, hostID, slug)
	return err
}

// The event offset is per host (one log per host).
func (s *Store) tamperOffset(ctx context.Context, hostID string) int64 {
	var offset sql.NullInt64
	_ = s.DB.QueryRowContext(ctx, `SELECT MAX(event_offset) FROM security_tamper WHERE host_id=?`, hostID).Scan(&offset)
	return offset.Int64
}

func (s *Store) setTamperOffset(ctx context.Context, hostID string, offset int64) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE security_tamper SET event_offset=? WHERE host_id=?`, offset, hostID)
}

var excludePattern = regexp.MustCompile(`^[A-Za-z0-9._*/-]{1,80}$`)

// excludeRegex turns "uploads" or "*.log" into an ERE over relative paths.
func excludeRegex(patterns []string) (string, error) {
	lines := []string{}
	for _, pattern := range patterns {
		pattern = strings.Trim(strings.TrimSpace(pattern), "/")
		if pattern == "" {
			continue
		}
		if !excludePattern.MatchString(pattern) || strings.Contains(pattern, "..") {
			return "", fmt.Errorf("%w: exclude %q (letters, digits, . _ - / and * only)", ErrInvalid, pattern)
		}
		quoted := regexp.QuoteMeta(pattern)
		quoted = strings.ReplaceAll(quoted, `\*`, `[^/]*`)
		if strings.Contains(pattern, "*") && !strings.Contains(pattern, "/") {
			lines = append(lines, `(^|/)`+quoted+`$`)
		} else {
			lines = append(lines, `(^|/)`+quoted+`(/|$)`)
		}
	}
	if len(lines) > 50 {
		return "", fmt.Errorf("%w: at most 50 excludes", ErrInvalid)
	}
	return strings.Join(lines, "\n"), nil
}

func validTamperRoot(root string) error {
	clean := path.Clean(root)
	if !strings.HasPrefix(root, "/") || clean != root || len(root) > 300 || strings.ContainsAny(root, "'\"`$\\;&|<>\n ") {
		return fmt.Errorf("%w: directory must be an absolute, normalised path", ErrInvalid)
	}
	// Too broad to protect as a whole.
	for _, broad := range []string{"/", "/var", "/home", "/opt", "/srv", "/root", "/var/www", "/data", "/www"} {
		if clean == broad {
			return fmt.Errorf("%w: %s is too broad; choose the website's own directory", ErrInvalid, root)
		}
	}
	// The panel's own files: upgrades would fail on locked files, and the
	// restore mode would undo what the panel writes. Sites it deploys under
	// apps/<name> can be protected.
	if clean == "/opt/server-panel" || (strings.HasPrefix(clean, "/opt/server-panel/") && !strings.HasPrefix(clean, "/opt/server-panel/apps/")) {
		return fmt.Errorf("%w: %s belongs to the panel itself", ErrInvalid, root)
	}
	// System directories and the panel's own data.
	for _, system := range []string{"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/proc", "/sys", "/dev", "/run", "/tmp", "/var/lib", "/var/log", "/var/spool"} {
		if clean == system || strings.HasPrefix(clean, system+"/") {
			return fmt.Errorf("%w: %s is a system directory", ErrInvalid, root)
		}
	}
	return nil
}

func (s *Service) tamper(ctx context.Context, hostID, args string, timeout time.Duration) (string, error) {
	output, err := s.runHelper(ctx, hostID, tamperHelperPath, tamperHelper, args, timeout)
	if err != nil {
		return "", err
	}
	if index := strings.Index(output, "__FAILED__"); index >= 0 {
		return output, errors.New(strings.TrimSpace(output[index+len("__FAILED__"):]))
	}
	return output, nil
}

// EnableTamper protects a directory (re-enabling updates mode and excludes
// and takes a new baseline).
func (s *Service) EnableTamper(ctx context.Context, hostID, domain, root, mode string, excludes []string) (TamperSite, error) {
	slug, err := siteSlug(domain)
	if err != nil {
		return TamperSite{}, err
	}
	if mode != "watch" && mode != "restore" && mode != "lock" {
		return TamperSite{}, fmt.Errorf("%w: mode", ErrInvalid)
	}
	if err := validTamperRoot(root); err != nil {
		return TamperSite{}, err
	}
	regex, err := excludeRegex(excludes)
	if err != nil {
		return TamperSite{}, err
	}
	args := fmt.Sprintf("enable %s %s %s", slug, shellQuote(root), mode)
	if regex != "" {
		args += " " + base64.StdEncoding.EncodeToString([]byte(regex+"\n"))
	}
	previous, previousErr := s.tamperSite(ctx, hostID, slug)
	site := TamperSite{HostID: hostID, Slug: slug, Domain: domain, Root: root, Mode: mode, Excludes: excludes, Status: "pending", Message: "正在开启", UpdatedAt: s.now()}
	// The record comes first, so what this changes on the host can always be
	// found and removed from the panel, whatever happens next.
	if err := s.Store.SaveTamperSite(ctx, site); err != nil {
		return site, err
	}
	output, err := s.tamper(ctx, hostID, args, 10*time.Minute)
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		if previousErr == nil {
			s.restoreTamperSite(cleanupCtx, previous, err)
		} else {
			s.dropFailedTamperSite(cleanupCtx, site, err)
		}
		return site, err
	}
	site.Status, site.Message, site.UpdatedAt = "active", "", s.now()
	if fields := strings.Fields(output[strings.Index(output, "__OK__")+6:]); len(fields) > 0 {
		site.Files, _ = strconv.Atoi(fields[0])
		if len(fields) > 1 && previousErr != nil && s.Store.tamperOffset(ctx, hostID) == 0 {
			// The first site since the log last had a reader: what is already
			// in it belongs to earlier protection.
			if size, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				defer s.Store.setTamperOffset(ctx, hostID, size)
			}
		}
	}
	if err := s.Store.SaveTamperSite(ctx, site); err != nil {
		return site, err
	}
	if previousErr == nil {
		s.settleTamperEvents(ctx, hostID, slug)
	}
	return site, nil
}

// settleTamperEvents reads what the host logged before a new baseline and
// closes the site's alerts: those changes are now accepted.
func (s *Service) settleTamperEvents(ctx context.Context, hostID, slug string) {
	if err := s.PollTamper(ctx, hostID); err != nil {
		log.Printf("security: tamper events %s/%s: %v", hostID, slug, err)
	}
	_, _ = s.Store.ResolveMissing(ctx, "tamper|"+hostID+"|"+slug, map[string]bool{}, s.now())
}

// dropFailedTamperSite removes what a failed first enable left on the host.
// If that fails too the record stays, so the operator can remove it later.
func (s *Service) dropFailedTamperSite(ctx context.Context, site TamperSite, cause error) {
	if _, err := s.tamper(ctx, site.HostID, "disable "+site.Slug, 5*time.Minute); err != nil {
		site.Status, site.Message, site.UpdatedAt = "failed", "开启失败（"+clip(cause.Error(), 200)+"），主机上可能留有配置或锁定；主机恢复后请点「关闭保护」清理", s.now()
		_ = s.Store.SaveTamperSite(ctx, site)
		return
	}
	_ = s.Store.DeleteTamperSite(ctx, site.HostID, site.Slug)
}

// restoreTamperSite puts back the protection a failed re-enable replaced (the
// helper has already unlocked a locked site by then).
func (s *Service) restoreTamperSite(ctx context.Context, previous TamperSite, cause error) {
	args := fmt.Sprintf("enable %s %s %s", previous.Slug, shellQuote(previous.Root), previous.Mode)
	regex, err := excludeRegex(previous.Excludes)
	if err == nil {
		if regex != "" {
			args += " " + base64.StdEncoding.EncodeToString([]byte(regex+"\n"))
		}
		_, err = s.tamper(ctx, previous.HostID, args, 10*time.Minute)
	}
	previous.UpdatedAt = s.now()
	if err != nil {
		previous.Status, previous.Message = "failed", "修改失败（"+clip(cause.Error(), 200)+"），也没能恢复原来的保护，这个站点现在可能没有受保护；请重新开启"
	} else {
		previous.Status, previous.Message = "active", ""
	}
	_ = s.Store.SaveTamperSite(ctx, previous)
}

func (s *Service) tamperSite(ctx context.Context, hostID, slug string) (TamperSite, error) {
	sites, err := s.Store.TamperSites(ctx, hostID)
	if err != nil {
		return TamperSite{}, err
	}
	for _, site := range sites {
		if site.Slug == slug {
			return site, nil
		}
	}
	return TamperSite{}, ErrNotFound
}

// AcceptTamper takes the current files as the new baseline (after a release).
func (s *Service) AcceptTamper(ctx context.Context, hostID, slug string) (TamperSite, error) {
	site, err := s.tamperSite(ctx, hostID, slug)
	if err != nil {
		return site, err
	}
	output, err := s.tamper(ctx, hostID, "accept "+slug, 10*time.Minute)
	if err != nil {
		return site, err
	}
	if fields := strings.Fields(output[strings.Index(output, "__OK__")+6:]); len(fields) > 0 {
		site.Files, _ = strconv.Atoi(fields[0])
	}
	site.UpdatedAt = s.now()
	_ = s.Store.SaveTamperSite(ctx, site)
	s.settleTamperEvents(ctx, hostID, slug)
	return site, nil
}

func (s *Service) UnlockTamper(ctx context.Context, hostID, slug string, minutes int) error {
	if _, err := s.tamperSite(ctx, hostID, slug); err != nil {
		return err
	}
	if minutes < 1 || minutes > 1440 {
		return fmt.Errorf("%w: minutes 1-1440", ErrInvalid)
	}
	_, err := s.tamper(ctx, hostID, fmt.Sprintf("unlock %s %d", slug, minutes), 5*time.Minute)
	return err
}

func (s *Service) DisableTamper(ctx context.Context, hostID, slug string) error {
	if _, err := s.tamperSite(ctx, hostID, slug); err != nil {
		return err
	}
	if _, err := s.tamper(ctx, hostID, "disable "+slug, 5*time.Minute); err != nil {
		return err
	}
	return s.Store.DeleteTamperSite(ctx, hostID, slug)
}

// TamperStatus returns the protected sites of a host with live state.
func (s *Service) TamperStatus(ctx context.Context, hostID string) ([]TamperSite, error) {
	sites, err := s.Store.TamperSites(ctx, hostID)
	if err != nil || len(sites) == 0 {
		return sites, err
	}
	output, err := s.tamper(ctx, hostID, "status", time.Minute)
	if err != nil {
		for index := range sites {
			sites[index].Message = "无法读取主机状态：" + err.Error()
		}
		return sites, nil
	}
	timer := ""
	live := map[string][]string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		switch fields[0] {
		case "SITE":
			if len(fields) >= 8 {
				live[fields[1]] = fields
			}
		case "TIMER":
			if len(fields) > 1 {
				timer = fields[1]
			}
		}
	}
	unix := func(value string) string {
		if seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && seconds > 0 {
			return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
		}
		return ""
	}
	for index := range sites {
		sites[index].Timer = timer
		// A panel restart can end an enable halfway.
		if sites[index].Status == "pending" && s.now().Sub(sites[index].UpdatedAt) > 15*time.Minute {
			sites[index].Status, sites[index].Message = "failed", "开启没有完成，请先关闭保护再重新开启"
		}
		fields, ok := live[sites[index].Slug]
		if !ok {
			if sites[index].Status != "pending" {
				sites[index].Status, sites[index].Message = "failed", "主机上没有这个站点的保护配置（可能被删除），请重新开启。"
			}
			continue
		}
		sites[index].Files, _ = strconv.Atoi(fields[4])
		sites[index].LastCheck, sites[index].UnlockUntil = unix(fields[5]), unix(fields[6])
		sites[index].SnapshotKB, _ = strconv.ParseInt(strings.TrimSpace(fields[7]), 10, 64)
	}
	return sites, nil
}

var tamperChange = map[string]string{"M": "被修改", "D": "被删除", "A": "新增文件"}
var tamperAction = map[string]string{"detected": "已发现", "restored": "已自动还原", "quarantined": "已移入隔离区"}

// PollTamper turns the host's new tamper events into Security Center events.
func (s *Service) PollTamper(ctx context.Context, hostID string) error {
	sites, err := s.Store.TamperSites(ctx, hostID)
	if err != nil || len(sites) == 0 {
		return err
	}
	bySlug := map[string]TamperSite{}
	for _, site := range sites {
		bySlug[site.Slug] = site
	}
	offset := s.Store.tamperOffset(ctx, hostID)
	output, err := s.tamper(ctx, hostID, "events "+strconv.FormatInt(offset, 10), time.Minute)
	if err != nil {
		return err
	}
	changes := map[string][]string{}
	consumed, size := int64(0), int64(-1)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "SIZE\t") {
			size, _ = strconv.ParseInt(strings.TrimPrefix(line, "SIZE\t"), 10, 64)
			if size < offset { // the log was rotated
				offset = 0
			}
			continue
		}
		if !strings.HasPrefix(line, "E\t") {
			continue
		}
		raw := strings.TrimPrefix(line, "E\t")
		consumed += int64(len(raw)) + 1
		fields := strings.Split(raw, "\t")
		if len(fields) < 5 {
			continue
		}
		kind := fields[2]
		if _, ok := tamperChange[kind]; !ok {
			continue // enabled, accepted, unlocked … are audit entries
		}
		at := fields[0]
		if seconds, err := strconv.ParseInt(at, 10, 64); err == nil {
			at = time.Unix(seconds, 0).Local().Format("01-02 15:04:05")
		}
		changes[fields[1]] = append(changes[fields[1]], fmt.Sprintf("%s %s%s（%s）", at, fields[3], tamperChange[kind], tamperAction[fields[4]]))
	}
	if size < 0 {
		return fmt.Errorf("unexpected tamper event output: %s", clip(output, 200))
	}
	for slug, lines := range changes {
		site := bySlug[slug]
		severity := High
		title := "网页文件被篡改：" + firstNonEmpty(site.Domain, slug)
		if site.Mode == "restore" {
			severity, title = Medium, "网页文件被篡改（已自动还原）："+firstNonEmpty(site.Domain, slug)
		}
		shown := lines
		if len(shown) > 20 {
			shown = append(shown[:20:20], fmt.Sprintf("… 另有 %d 项", len(lines)-20))
		}
		_, _, err := s.Record(ctx, Event{Category: CategoryIntrusion, Rule: "web.tamper", Severity: severity, HostID: hostID, Count: len(lines),
			Fingerprint: "tamper|" + hostID + "|" + slug, Title: title,
			Detail:   fmt.Sprintf("受保护目录 %s 中有 %d 处变化：\n%s\n如果是正常发布，请在网站的「防篡改」中点击「更新基线」；锁定模式下发布前可临时解锁。", site.Root, len(lines), strings.Join(shown, "\n")),
			Evidence: map[string]string{"method": MethodBaseline, "path": site.Root, "mode": site.Mode, "changes": strconv.Itoa(len(lines))}})
		if err != nil {
			log.Printf("security: tamper event %s/%s: %v", hostID, slug, err)
		}
	}
	s.Store.setTamperOffset(ctx, hostID, offset+consumed)
	return nil
}

var tamperPolling sync.Mutex

// pollAllTamper is called by the background loop; it runs in the background
// and skips a round while the previous one is still busy.
func (s *Service) pollAllTamper(ctx context.Context) {
	if !tamperPolling.TryLock() {
		return
	}
	go func() {
		defer tamperPolling.Unlock()
		s.pollTamperHosts(ctx)
	}()
}

func (s *Service) pollTamperHosts(ctx context.Context) {
	sites, err := s.Store.TamperSites(ctx, "")
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, site := range sites {
		if seen[site.HostID] {
			continue
		}
		seen[site.HostID] = true
		if s.agentOffline(ctx, site.HostID) {
			continue
		}
		pollCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		logPollFailure("tamper", site.HostID, s.PollTamper(pollCtx, site.HostID))
		cancel()
	}
}
