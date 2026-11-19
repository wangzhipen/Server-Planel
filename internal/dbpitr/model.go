// Package dbpitr is database point-in-time recovery (log audit LA8b): an
// opt-in setting that turns on the MySQL binlog or PostgreSQL WAL archive,
// takes a daily base backup, restores a database as it was at a chosen
// second into a new database, and scans the logs every five minutes for
// DROP, TRUNCATE and mass DELETE statements.
package dbpitr

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// EngineMySQL covers MySQL and MariaDB (one saved connection).
	EngineMySQL    = "mysql"
	EnginePostgres = "postgresql"

	// Root holds base backups, the WAL archive and restore jobs.
	Root = "/var/lib/server-panel/pitr"
	// KeepDays is how far back a restore can go.
	KeepDays = 7
	// BaseEvery is how often a base backup is taken.
	BaseEvery = 24 * time.Hour
	// ScanEvery is how often the logs are scanned for deletes.
	ScanEvery = 5 * time.Minute
	// BulkRows deleted by one statement (MySQL) or between two scans
	// (PostgreSQL) is a mass delete; NoWhereRows is enough for a DELETE
	// without a WHERE clause, or a table emptied.
	BulkRows    = 1000
	NoWhereRows = 100
	// TrialMinutes is how long the database is watched after enabling.
	TrialMinutes = 10
	// TrialKind is the trial kind of enabling.
	TrialKind = "db_pitr"
	// MinPostgres is the oldest PostgreSQL major version supported
	// (recovery.signal arrived in 12).
	MinPostgres = 12
	// ArchiveTimeout forces a WAL switch so at most this many seconds of
	// changes wait to be archived.
	ArchiveTimeout = 300
)

// Finding kinds.
const (
	FindDrop       = "drop"
	FindBulkDelete = "bulk_delete"
)

// Restore states.
const (
	RestoreRunning = "running"
	RestoreDone    = "done"
	RestoreFailed  = "failed"
)

var (
	ErrInvalid     = errors.New("point-in-time recovery request is invalid")
	ErrUnavailable = errors.New("point-in-time recovery is unavailable")
	ErrUnsupported = errors.New("point-in-time recovery is not supported on this database")
	ErrFailed      = errors.New("point-in-time recovery failed")
	ErrOff         = errors.New("point-in-time recovery is not turned on")
	ErrNoBase      = errors.New("no base backup covers that time")
	ErrBusy        = errors.New("a restore is already running on this host")
)

// Conn is how the panel logs in to the database on its host.
type Conn struct {
	Engine   string // mysql | mariadb | postgresql
	Port     int
	User     string
	Password string
}

func (c Conn) postgres() bool { return c.Engine == EnginePostgres }

func (c Conn) valid() bool {
	return (c.Engine == EngineMySQL || c.Engine == "mariadb" || c.Engine == EnginePostgres) && c.Port > 0 && c.Port < 65536 && c.User != "" && !strings.ContainsAny(c.User, "\x00\n\r")
}

// Engine is the setting's engine for a page engine name.
func Engine(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "mysql", "mariadb":
		return EngineMySQL, true
	case "postgresql", "postgres":
		return EnginePostgres, true
	}
	return "", false
}

// Config is the setting of one database server on a host.
type Config struct {
	HostID  string `json:"hostId"`
	Engine  string `json:"engine"`
	Enabled bool   `json:"enabled"`
	// Audit also records the statements (PostgreSQL log_statement=ddl and
	// a log prefix with the account; MySQL the original statement of each
	// row change).
	Audit bool `json:"audit"`
	// The saved connection the panel uses in the background, and whose.
	Port         int    `json:"port"`
	CredentialID string `json:"-"`
	OwnerID      string `json:"-"`
	OwnerRole    string `json:"-"`
	Flavor       string `json:"flavor,omitempty"`
	Version      string `json:"version,omitempty"`
	Unit         string `json:"unit,omitempty"`
	// ConfigPath is the file enabling changed (trial capture).
	ConfigPath string `json:"configPath,omitempty"`
	// Restarted: enabling restarted the server (disabling will too).
	Restarted bool `json:"restarted"`
	// Set lists what enabling changed (to undo on disable).
	Set       []string  `json:"set,omitempty"`
	TrialID   string    `json:"trialId,omitempty"`
	EnabledAt time.Time `json:"enabledAt,omitempty"`
	LastBase  time.Time `json:"lastBase,omitempty"`
	LastScan  time.Time `json:"lastScan,omitempty"`
	// Earliest is the earliest time a restore can go back to.
	Earliest     time.Time `json:"earliest,omitempty"`
	ArchiveBytes int64     `json:"archiveBytes"`
	// Cursor is where the scan stopped (MySQL "file pos"; PostgreSQL a
	// JSON object of the log offset and row delete counters).
	Cursor    string    `json:"-"`
	Error     string    `json:"error,omitempty"`
	BaseError string    `json:"baseError,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Base is one base backup.
type Base struct {
	HostID string    `json:"hostId"`
	Engine string    `json:"engine"`
	Stamp  string    `json:"stamp"`
	At     time.Time `json:"at"`
	Bytes  int64     `json:"bytes"`
	// Databases maps each database in a MySQL base to its binlog start
	// ("file pos"); PostgreSQL bases hold the whole server.
	Databases map[string]string `json:"databases,omitempty"`
	// WAL is the first WAL file a PostgreSQL base needs.
	WAL string `json:"wal,omitempty"`
}

// Restore is one point-in-time restore into a new database.
type Restore struct {
	ID         string     `json:"id"`
	HostID     string     `json:"hostId"`
	Engine     string     `json:"engine"`
	Database   string     `json:"database"`
	Name       string     `json:"name"`
	At         time.Time  `json:"at"`
	Base       string     `json:"base"`
	State      string     `json:"state"`
	Message    string     `json:"message,omitempty"`
	UserID     string     `json:"userId"`
	Username   string     `json:"username"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Finding is one delete the scan found.
type Finding struct {
	HostID    string
	Engine    string
	Kind      string
	At        time.Time
	Database  string
	Table     string
	Statement string
	Rows      int64
	Thread    string
	// User and Client come from the database log (certain) or from the
	// session still open at scan time (Session).
	User    string
	Client  string
	Session bool
	// Source: binlog, log (PostgreSQL statement log) or stats.
	Source string
}

// Change is one setting enabling changes.
type Change struct {
	Name    string `json:"name"`
	From    string `json:"from"`
	To      string `json:"to"`
	Restart bool   `json:"restart"`
}

// Preview is what enabling would do.
type Preview struct {
	Engine     string   `json:"engine"`
	Flavor     string   `json:"flavor"`
	Version    string   `json:"version"`
	Unit       string   `json:"unit"`
	ConfigPath string   `json:"configPath"`
	Changes    []Change `json:"changes"`
	Restart    bool     `json:"restart"`
	DataBytes  int64    `json:"dataBytes"`
	FreeBytes  int64    `json:"freeBytes"`
	// NeedBytes is a rough estimate of the space bases and logs take.
	NeedBytes int64 `json:"needBytes"`
	// Blockers stop enabling; Warnings do not.
	Blockers []string `json:"blockers,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,63}$`)

// ValidName reports whether name can be a restored database's name.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// ValidDatabase reports whether a source database name is safe to put in
// scripts (letters, digits, _, $ and -).
func ValidDatabase(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, char := range name {
		if !(char == '_' || char == '$' || char == '-' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

// DefaultName is the new database a restore goes into.
func DefaultName(database string, at time.Time) string {
	base := strings.Map(func(r rune) rune {
		if r == '-' || r == '$' {
			return '_'
		}
		return r
	}, database)
	suffix := "_at_" + at.UTC().Format("0102_1504")
	if len(base)+len(suffix) > 63 {
		base = base[:63-len(suffix)]
	}
	return base + suffix
}

// StampLayout names base backup directories.
const StampLayout = "20060102T150405Z"

// Keep is which bases to keep at now: every base from the last KeepDays
// days, plus the newest one older than that (it covers the start of the
// window).
func Keep(bases []Base, now time.Time) map[string]bool {
	sorted := append([]Base(nil), bases...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].At.After(sorted[j].At) })
	keep := map[string]bool{}
	cutoff := now.Add(-KeepDays * 24 * time.Hour)
	for _, base := range sorted {
		if !base.At.Before(cutoff) {
			keep[base.Stamp] = true
			continue
		}
		keep[base.Stamp] = true
		break
	}
	return keep
}

// BaseFor is the newest base at or before at that holds database (any
// base for PostgreSQL).
func BaseFor(bases []Base, engine, database string, at time.Time) (Base, bool) {
	var best Base
	found := false
	for _, base := range bases {
		if base.At.After(at) {
			continue
		}
		if engine == EngineMySQL {
			if _, ok := base.Databases[database]; !ok {
				continue
			}
		}
		if !found || base.At.After(best.At) {
			best, found = base, true
		}
	}
	return best, found
}

// Earliest is the earliest restorable time given the kept bases.
func Earliest(bases []Base) time.Time {
	var out time.Time
	for _, base := range bases {
		if out.IsZero() || base.At.Before(out) {
			out = base.At
		}
	}
	return out
}
