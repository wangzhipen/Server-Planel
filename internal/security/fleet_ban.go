package security

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Fleet-Wide Ban Sync (P1-1): bans or unbans a malicious IP/CIDR across all
// managed hosts in one click, with strict IP validation, loopback protection,
// TTL auto-expiry metadata, and durable DB persistence.

type FleetBanRecord struct {
	ID           string    `json:"id"`
	IP           string    `json:"ip"`
	Reason       string    `json:"reason,omitempty"`
	TTLHours     int       `json:"ttlHours"`
	Status       string    `json:"status"` // active | lifted
	AppliedHosts int       `json:"appliedHosts"`
	FailedHosts  int       `json:"failedHosts"`
	CreatedBy    string    `json:"createdBy"`
	CreatedAt    time.Time `json:"createdAt"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

type FleetBanInput struct {
	IP       string `json:"ip"`
	Reason   string `json:"reason,omitempty"`
	TTLHours int    `json:"ttlHours,omitempty"` // default 24, max 720
}

var (
	fleetBanMu    sync.Mutex
	fleetBanDB    *sql.DB
	fleetBanReady bool
	fleetBanMem   []FleetBanRecord
)

func SetFleetBanDB(db *sql.DB) {
	fleetBanMu.Lock()
	defer fleetBanMu.Unlock()
	fleetBanDB = db
	fleetBanReady = false
}

func ensureFleetBanTable(ctx context.Context) *sql.DB {
	fleetBanMu.Lock()
	defer fleetBanMu.Unlock()
	if fleetBanDB == nil {
		return nil
	}
	if !fleetBanReady {
		_, _ = fleetBanDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS security_fleet_bans (
			id TEXT PRIMARY KEY,
			ip TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT '',
			ttl_hours INTEGER NOT NULL DEFAULT 24,
			status TEXT NOT NULL DEFAULT 'active',
			applied_hosts INTEGER NOT NULL DEFAULT 0,
			failed_hosts INTEGER NOT NULL DEFAULT 0,
			created_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			expires_at TEXT NOT NULL
		)`)
		fleetBanReady = true
	}
	return fleetBanDB
}

// ValidateBanIP validates an IP or CIDR and refuses loopback/unspecified addresses.
func ValidateBanIP(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n;&|`$<>'\" ") {
		return "", errors.New("invalid IP or CIDR")
	}
	if ip := net.ParseIP(s); ip != nil {
		if ip.IsLoopback() || ip.IsUnspecified() {
			return "", errors.New("refusing to ban loopback or unspecified IP")
		}
		return ip.String(), nil
	}
	ip, ipNet, err := net.ParseCIDR(s)
	if err != nil {
		return "", errors.New("invalid IP or CIDR format")
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return "", errors.New("refusing to ban loopback or unspecified CIDR")
	}
	ones, _ := ipNet.Mask.Size()
	if ones < 8 {
		return "", errors.New("CIDR prefix too broad (minimum /8)")
	}
	return ipNet.String(), nil
}

// BuildLinuxBanCommand returns a safe, idempotent firewall ban/unban command.
func BuildLinuxBanCommand(ip string, unban bool) (string, error) {
	clean, err := ValidateBanIP(ip)
	if err != nil {
		return "", err
	}
	if unban {
		return fmt.Sprintf(`if command -v ufw >/dev/null 2>&1; then ufw delete deny from '%s' >/dev/null 2>&1 || true; fi; if command -v iptables >/dev/null 2>&1; then iptables -D INPUT -s '%s' -j DROP 2>/dev/null || true; fi`, clean, clean), nil
	}
	return fmt.Sprintf(`if command -v ufw >/dev/null 2>&1; then ufw insert 1 deny from '%s' >/dev/null 2>&1 || true; elif command -v iptables >/dev/null 2>&1; then iptables -C INPUT -s '%s' -j DROP 2>/dev/null || iptables -I INPUT 1 -s '%s' -j DROP; fi`, clean, clean, clean), nil
}

func ListFleetBans(ctx context.Context) []FleetBanRecord {
	if db := ensureFleetBanTable(ctx); db != nil {
		rows, err := db.QueryContext(ctx,
			`SELECT id, ip, reason, ttl_hours, status, applied_hosts, failed_hosts, created_by, created_at, expires_at
			 FROM security_fleet_bans ORDER BY created_at DESC LIMIT 100`)
		if err == nil {
			defer rows.Close()
			out := []FleetBanRecord{}
			for rows.Next() {
				var r FleetBanRecord
				var createdRaw, expRaw string
				if rows.Scan(&r.ID, &r.IP, &r.Reason, &r.TTLHours, &r.Status, &r.AppliedHosts, &r.FailedHosts, &r.CreatedBy, &createdRaw, &expRaw) == nil {
					r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
					r.ExpiresAt, _ = time.Parse(time.RFC3339Nano, expRaw)
					out = append(out, r)
				}
			}
			return out
		}
	}
	fleetBanMu.Lock()
	defer fleetBanMu.Unlock()
	out := make([]FleetBanRecord, len(fleetBanMem))
	copy(out, fleetBanMem)
	return out
}

func SaveFleetBan(ctx context.Context, rec FleetBanRecord) (FleetBanRecord, error) {
	if rec.ID == "" {
		rec.ID = uuid.NewString()
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	if rec.TTLHours <= 0 {
		rec.TTLHours = 24
	}
	if rec.TTLHours > 720 {
		rec.TTLHours = 720
	}
	if rec.ExpiresAt.IsZero() {
		rec.ExpiresAt = rec.CreatedAt.Add(time.Duration(rec.TTLHours) * time.Hour)
	}
	if rec.Status == "" {
		rec.Status = "active"
	}
	if db := ensureFleetBanTable(ctx); db != nil {
		_, err := db.ExecContext(ctx,
			`INSERT INTO security_fleet_bans (id, ip, reason, ttl_hours, status, applied_hosts, failed_hosts, created_by, created_at, expires_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (id) DO UPDATE SET status=excluded.status, applied_hosts=excluded.applied_hosts, failed_hosts=excluded.failed_hosts`,
			rec.ID, rec.IP, rec.Reason, rec.TTLHours, rec.Status, rec.AppliedHosts, rec.FailedHosts,
			rec.CreatedBy, rec.CreatedAt.Format(time.RFC3339Nano), rec.ExpiresAt.Format(time.RFC3339Nano),
		)
		return rec, err
	}
	fleetBanMu.Lock()
	fleetBanMem = append([]FleetBanRecord{rec}, fleetBanMem...)
	fleetBanMu.Unlock()
	return rec, nil
}

func MarkFleetBanLifted(ctx context.Context, id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("ban id is required")
	}
	if db := ensureFleetBanTable(ctx); db != nil {
		var ip string
		if err := db.QueryRowContext(ctx, `SELECT ip FROM security_fleet_bans WHERE id = ?`, id).Scan(&ip); err != nil {
			return "", errors.New("fleet ban not found")
		}
		_, err := db.ExecContext(ctx, `UPDATE security_fleet_bans SET status = 'lifted' WHERE id = ?`, id)
		return ip, err
	}
	fleetBanMu.Lock()
	defer fleetBanMu.Unlock()
	for i := range fleetBanMem {
		if fleetBanMem[i].ID == id {
			fleetBanMem[i].Status = "lifted"
			return fleetBanMem[i].IP, nil
		}
	}
	return "", errors.New("fleet ban not found")
}
