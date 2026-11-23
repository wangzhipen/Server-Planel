package dbpitr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
)

// RunFunc runs a script as root on a host and returns its output.
type RunFunc func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, error)

// System is the account background work runs as.
var System = hosts.User{ID: "system", Role: "admin"}

// Service turns point-in-time recovery on and off and runs it.
type Service struct {
	Store  *Store
	Run    RunFunc
	Trials *trial.Service
	// Resolve is a setting's saved login, for background work.
	Resolve func(ctx context.Context, config Config) (Conn, error)
	// Online says a host can be reached now (nil: always).
	Online func(ctx context.Context, hostID string) bool
	// Found is told about every delete the scan finds.
	Found func(ctx context.Context, finding Finding)
	Now   func() time.Time

	mu      sync.Mutex
	working map[string]bool
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) ready() error {
	if s == nil || s.Store == nil || s.Run == nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) claim(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.working == nil {
		s.working = map[string]bool{}
	}
	if s.working[key] {
		return false
	}
	s.working[key] = true
	return true
}

func (s *Service) release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.working, key)
}

func (s *Service) run(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, error) {
	output, err := s.Run(ctx, user, hostID, script, timeout)
	if err := outcome(output, err); err != nil {
		return output, err
	}
	return output, nil
}

// status is what statusScript read.
type status struct {
	Engine   string
	Flavor   string
	Version  string
	ServerID int64
	LogBin   bool
	Format   string
	DataDir  string
	// ExpireVar is the binlog expiry variable the server has, Expire its
	// value in seconds.
	ExpireVar  string
	Expire     int64
	RowsVar    string
	RowsOn     bool
	Size       int64
	Free       int64
	Archive    int64
	Dir        string
	Unit       string
	HaveDump   bool
	HaveBinlog bool
	// PostgreSQL.
	VersionNum     int
	WalLevel       string
	ArchiveMode    string
	LogStatement   string
	ArchiveCommand string
	ArchiveTimeout int
	Prefix         string
	Super          bool
	Tablespaces    int
	Bin            string
	HavePostgres   bool
}

func atoi64(text string) int64 {
	value, _ := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	return value
}

func on(text string) bool {
	switch strings.ToUpper(strings.TrimSpace(text)) {
	case "1", "ON", "TRUE", "T", "YES":
		return true
	}
	return false
}

func parseStatus(engine, output string) status {
	st := status{Engine: engine}
	value := func(name string) string { text, _ := Line(output, name); return text }
	for _, have := range Lines(output, "HAVE") {
		switch strings.TrimSpace(have) {
		case "dump":
			st.HaveDump = true
		case "binlog":
			st.HaveBinlog = true
		case "postgres":
			st.HavePostgres = true
		}
	}
	st.Size, st.Free, st.Archive = atoi64(value("SIZE")), atoi64(value("FREE")), atoi64(value("ARCHIVE"))
	st.Unit, st.Dir = value("UNIT"), value("DIR")
	if engine == EnginePostgres {
		parts := strings.SplitN(value("VER"), "|", 5)
		for len(parts) < 5 {
			parts = append(parts, "")
		}
		st.Flavor = "postgresql"
		st.VersionNum = int(atoi64(parts[0]))
		if st.VersionNum > 0 {
			st.Version = fmt.Sprintf("%d.%d", st.VersionNum/10000, st.VersionNum%10000)
		}
		st.WalLevel, st.ArchiveMode, st.LogStatement, st.DataDir = parts[1], parts[2], parts[3], parts[4]
		st.ArchiveCommand = value("ARCHCMD")
		st.ArchiveTimeout = int(atoi64(value("ARCHTIMEOUT")))
		st.Prefix = value("PREFIX")
		st.Super = on(value("SUPER"))
		st.Tablespaces = int(atoi64(value("TABLESPACES")))
		st.Bin = value("BIN")
		return st
	}
	parts := strings.SplitN(value("VER"), "|", 5)
	for len(parts) < 5 {
		parts = append(parts, "")
	}
	st.Version = parts[0]
	st.Flavor = "mysql"
	if strings.Contains(strings.ToLower(st.Version), "mariadb") {
		st.Flavor = "mariadb"
	}
	st.ServerID, st.LogBin, st.Format, st.DataDir = atoi64(parts[1]), on(parts[2]), strings.ToUpper(parts[3]), parts[4]
	if text := value("EXPIRESEC"); text != "" {
		st.ExpireVar, st.Expire = "binlog_expire_logs_seconds", atoi64(text)
	} else if text := value("EXPIREDAYS"); text != "" {
		st.ExpireVar, st.Expire = "expire_logs_days", atoi64(text)*86400
	}
	if text := value("ROWSQUERY"); text != "" {
		st.RowsVar, st.RowsOn = "binlog_rows_query_log_events", on(text)
	} else if text := value("ANNOTATE"); text != "" {
		st.RowsVar, st.RowsOn = "binlog_annotate_row_events", on(text)
	}
	return st
}

func (s *Service) status(ctx context.Context, user hosts.User, hostID string, conn Conn) (status, error) {
	output, err := s.run(ctx, user, hostID, statusScript(conn), 2*time.Minute)
	if err != nil {
		return status{}, err
	}
	engine, _ := Engine(conn.Engine)
	return parseStatus(engine, output), nil
}

// plan is a preview plus how to apply it.
type plan struct {
	Preview
	file    string   // MySQL drop-in
	dynamic []string // MySQL settings applied without a restart
	sql     []string // PostgreSQL ALTER SYSTEM statements
	set     []string // names changed (undone on disable)
}

// keepSeconds is the binlog expiry enabling asks for (a day more than the
// restore window, so the oldest kept base still has its binlog).
const keepSeconds = (KeepDays + 1) * 86400

// OurArchiveCommand reports whether command is the panel's archive.
func OurArchiveCommand(command string) bool { return strings.Contains(command, Root+"/postgresql/wal") }

func buildPlan(st status, audit bool) plan {
	p := plan{Preview: Preview{Engine: st.Engine, Flavor: st.Flavor, Version: st.Version, Unit: st.Unit, DataBytes: st.Size, FreeBytes: st.Free}}
	p.Changes, p.Blockers, p.Warnings = []Change{}, []string{}, []string{}
	if st.Engine == EnginePostgres {
		p.ConfigPath = strings.TrimRight(st.DataDir, "/") + "/postgresql.auto.conf"
		p.NeedBytes = st.Size * 3
		if st.VersionNum > 0 && st.VersionNum/10000 < MinPostgres {
			p.Blockers = append(p.Blockers, fmt.Sprintf("需要 PostgreSQL %d 或更新版本（现在是 %s）", MinPostgres, st.Version))
		}
		if !st.Super {
			p.Blockers = append(p.Blockers, "保存的数据库账号不是超级用户，无法修改服务器设置")
		}
		if st.Bin == "" {
			p.Blockers = append(p.Blockers, "找不到 pg_basebackup 和 pg_ctl（PostgreSQL 服务端程序）")
		}
		if st.Unit == "" {
			p.Blockers = append(p.Blockers, "PostgreSQL 不是以系统服务运行（可能在容器里），无法自动修改配置")
		}
		if !st.HavePostgres {
			p.Blockers = append(p.Blockers, "主机上没有 postgres 系统账号")
		}
		if st.Tablespaces > 0 {
			p.Blockers = append(p.Blockers, "数据库使用了自定义表空间，暂不支持时间点恢复")
		}
		if st.ArchiveCommand != "" && st.ArchiveCommand != "(disabled)" && !OurArchiveCommand(st.ArchiveCommand) && st.ArchiveMode != "off" {
			p.Blockers = append(p.Blockers, fmt.Sprintf("已经有 WAL 归档设置（archive_command = %s），面板不覆盖它", st.ArchiveCommand))
		}
		add := func(name, from, to string, restart bool) {
			p.Changes = append(p.Changes, Change{Name: name, From: from, To: to, Restart: restart})
			p.sql = append(p.sql, "ALTER SYSTEM SET "+name+" = '"+to+"'")
			p.set = append(p.set, name)
			if restart {
				p.Restart = true
			}
		}
		if st.WalLevel == "minimal" {
			add("wal_level", st.WalLevel, "replica", true)
		}
		if st.ArchiveMode != "on" && st.ArchiveMode != "always" {
			add("archive_mode", st.ArchiveMode, "on", true)
		}
		if !OurArchiveCommand(st.ArchiveCommand) {
			add("archive_command", st.ArchiveCommand, ArchiveCommand, false)
		}
		if st.ArchiveTimeout <= 0 || st.ArchiveTimeout > ArchiveTimeout {
			add("archive_timeout", strconv.Itoa(st.ArchiveTimeout), strconv.Itoa(ArchiveTimeout), false)
		}
		if audit {
			if st.LogStatement == "none" || st.LogStatement == "" {
				add("log_statement", st.LogStatement, "ddl", false)
			}
			if !strings.Contains(st.Prefix, "%u") {
				add("log_line_prefix", st.Prefix, "%m [%p] %q%u@%d %h ", false)
				p.Warnings = append(p.Warnings, "日志每行的前缀会加上账号、数据库和客户端地址，读日志的脚本可能要跟着调整")
			}
		}
		if p.Restart {
			p.Warnings = append(p.Warnings, "需要重启 PostgreSQL，正在进行的连接会断开，通常几秒内恢复")
		}
	} else {
		if st.Dir != "" {
			p.ConfigPath = st.Dir + "/" + MySQLConfigFile
		}
		p.NeedBytes = st.Size * 3
		if !st.HaveDump {
			p.Blockers = append(p.Blockers, "主机上没有 mysqldump")
		}
		if !st.HaveBinlog {
			p.Blockers = append(p.Blockers, "主机上没有 mysqlbinlog")
		}
		if st.Dir == "" {
			p.Blockers = append(p.Blockers, "找不到 MySQL 配置目录（/etc/mysql 或 /etc/my.cnf.d），数据库可能运行在容器里")
		}
		if st.Unit == "" {
			p.Blockers = append(p.Blockers, "数据库不是以系统服务运行（可能在容器里），无法自动修改配置")
		}
		lines := []string{"# Written by Server Panel (point-in-time recovery).", "[mysqld]"}
		if !st.LogBin {
			if st.ServerID == 0 {
				lines = append(lines, "server-id = 1")
				p.Changes = append(p.Changes, Change{Name: "server_id", From: "0", To: "1", Restart: true})
			}
			lines = append(lines, "log_bin = mysql-bin")
			p.Changes = append(p.Changes, Change{Name: "log_bin", From: "OFF", To: "ON", Restart: true})
			p.Restart = true
			p.set = append(p.set, "log_bin")
		}
		lines = append(lines, "binlog_format = ROW")
		if st.Format != "ROW" {
			p.Changes = append(p.Changes, Change{Name: "binlog_format", From: st.Format, To: "ROW", Restart: !st.LogBin})
			p.dynamic = append(p.dynamic, "SET GLOBAL binlog_format = 'ROW'")
			if st.LogBin {
				p.Warnings = append(p.Warnings, "binlog 改为 ROW 格式后会变大；已有的从库不受影响")
			}
		}
		if st.ExpireVar != "" && (st.Expire > 0 && st.Expire < keepSeconds || st.Expire == 0 && !st.LogBin) {
			if st.ExpireVar == "expire_logs_days" {
				days := strconv.Itoa(keepSeconds / 86400)
				lines = append(lines, "expire_logs_days = "+days)
				p.dynamic = append(p.dynamic, "SET GLOBAL expire_logs_days = "+days)
				p.Changes = append(p.Changes, Change{Name: "expire_logs_days", From: strconv.FormatInt(st.Expire/86400, 10), To: days, Restart: !st.LogBin})
			} else {
				lines = append(lines, "binlog_expire_logs_seconds = "+strconv.Itoa(keepSeconds))
				p.dynamic = append(p.dynamic, "SET GLOBAL binlog_expire_logs_seconds = "+strconv.Itoa(keepSeconds))
				p.Changes = append(p.Changes, Change{Name: "binlog_expire_logs_seconds", From: strconv.FormatInt(st.Expire, 10), To: strconv.Itoa(keepSeconds), Restart: !st.LogBin})
			}
		}
		if audit && st.RowsVar != "" {
			lines = append(lines, st.RowsVar+" = ON")
			if !st.RowsOn {
				p.dynamic = append(p.dynamic, "SET GLOBAL "+st.RowsVar+" = ON")
				p.Changes = append(p.Changes, Change{Name: st.RowsVar, From: "OFF", To: "ON", Restart: !st.LogBin})
				p.set = append(p.set, st.RowsVar)
			}
		}
		if p.Restart {
			p.Warnings = append(p.Warnings, "需要重启数据库，正在进行的连接会断开，通常几秒内恢复")
		}
		p.Warnings = append(p.Warnings, "MySQL 的 binlog 不记录执行语句的账号；删除卡片只能给出语句和当时还在的连接")
		p.file = strings.Join(lines, "\n") + "\n"
	}
	if st.Free > 0 && st.Size > 0 && st.Free < st.Size {
		p.Blockers = append(p.Blockers, fmt.Sprintf("磁盘剩余空间（%d 字节）不够放一份基础备份（约 %d 字节）", st.Free, st.Size))
	} else if st.Free > 0 && p.NeedBytes > st.Free {
		p.Warnings = append(p.Warnings, "磁盘剩余空间可能不够保留 7 天的备份和日志，空间不足时会跳过当天的基础备份")
	}
	return p
}

// Preview says what enabling would change on the server conn logs in to.
func (s *Service) Preview(ctx context.Context, user hosts.User, hostID string, conn Conn, audit bool) (Preview, error) {
	if err := s.ready(); err != nil {
		return Preview{}, err
	}
	if !conn.valid() {
		return Preview{}, ErrInvalid
	}
	st, err := s.status(ctx, user, hostID, conn)
	if err != nil {
		return Preview{}, err
	}
	return buildPlan(st, audit).Preview, nil
}

// Settings is a server's setting with its bases and restores.
type Settings struct {
	Config   Config    `json:"config"`
	Bases    []Base    `json:"bases"`
	Restores []Restore `json:"restores"`
}

// Settings returns a server's setting; running restores are checked first.
func (s *Service) Settings(ctx context.Context, hostID, engine string) (Settings, error) {
	if err := s.ready(); err != nil {
		return Settings{}, err
	}
	s.pollRestores(ctx, hostID)
	config, _, err := s.Store.Config(ctx, hostID, engine)
	if err != nil {
		return Settings{}, err
	}
	bases, err := s.Store.Bases(ctx, hostID, engine)
	if err != nil {
		return Settings{}, err
	}
	restores, err := s.Store.Restores(ctx, hostID, false, 20)
	if err != nil {
		return Settings{}, err
	}
	own := []Restore{}
	for _, restore := range restores {
		if restore.Engine == engine {
			own = append(own, restore)
		}
	}
	return Settings{Config: config, Bases: bases, Restores: own}, nil
}

// Enable turns point-in-time recovery on: the change goes on trial (the
// database is watched for TrialMinutes and the configuration put back if
// it goes down), then the first base backup starts.
func (s *Service) Enable(ctx context.Context, user hosts.User, hostID string, conn Conn, credentialID string, audit bool) (Config, string, error) {
	if err := s.ready(); err != nil {
		return Config{}, "", err
	}
	engine, ok := Engine(conn.Engine)
	if !ok || !conn.valid() || credentialID == "" {
		return Config{}, "", ErrInvalid
	}
	key := "enable:" + hostID + ":" + engine
	if !s.claim(key) {
		return Config{}, "", ErrBusy
	}
	defer s.release(key)
	st, err := s.status(ctx, user, hostID, conn)
	if err != nil {
		return Config{}, "", err
	}
	p := buildPlan(st, audit)
	if len(p.Blockers) > 0 {
		return Config{}, "", fmt.Errorf("%w: %s", ErrUnsupported, strings.Join(p.Blockers, "；"))
	}
	unit := unitPattern(engine, st.Unit)
	trialID := ""
	if s.Trials != nil && p.ConfigPath != "" {
		started, err := s.Trials.Start(ctx, trial.Begin{Kind: TrialKind, Target: trial.Target{HostID: hostID, Object: engine + "|" + p.ConfigPath, Label: label(engine), Service: unit}, ActorKind: trial.ActorUser, ActorID: user.ID, Minutes: TrialMinutes})
		if err != nil {
			return Config{}, "", err
		}
		trialID = started.ID
	}
	var script string
	if engine == EnginePostgres {
		script = postgresEnableScript(conn, p.sql, p.Restart)
	} else {
		script = mysqlEnableScript(conn, p.file, p.Restart, p.dynamic)
	}
	output, err := s.run(ctx, user, hostID, script, 5*time.Minute)
	if err != nil {
		if trialID != "" {
			_ = s.Trials.Discard(context.WithoutCancel(ctx), trialID)
		}
		return Config{}, "", err
	}
	config, _, err := s.Store.Config(ctx, hostID, engine)
	if err != nil {
		return Config{}, "", err
	}
	now := s.now()
	config.Enabled, config.Audit, config.Port = true, audit, conn.Port
	config.CredentialID, config.OwnerID, config.OwnerRole = credentialID, user.ID, user.Role
	config.Flavor, config.Version, config.Unit = st.Flavor, st.Version, st.Unit
	config.ConfigPath = p.ConfigPath
	if path, ok := Line(output, "FILE"); ok && path != "" {
		config.ConfigPath = path
	}
	config.Restarted = p.Restart || config.Restarted && config.Enabled
	config.Set = mergeNames(config.Set, p.set)
	config.TrialID, config.EnabledAt, config.UpdatedAt = trialID, now, now
	config.Error, config.Cursor = "", ""
	if err := s.Store.SaveConfig(ctx, config); err != nil {
		return Config{}, "", err
	}
	go s.baseInBackground(hostID, engine, conn)
	return config, trialID, nil
}

func mergeNames(a, b []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, name := range append(append([]string{}, a...), b...) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func label(engine string) string {
	if engine == EnginePostgres {
		return "PostgreSQL 时间点恢复"
	}
	return "MySQL 时间点恢复"
}

// unitPattern is the unit name the trial watches.
func unitPattern(engine, unit string) string {
	if unit == "" {
		if engine == EnginePostgres {
			return "postgresql*.service"
		}
		return "mysql.service"
	}
	if !strings.Contains(unit, ".") {
		return unit + ".service"
	}
	return unit
}

// Disable turns it off: the settings enabling changed are undone (with a
// restart when enabling needed one) and the bases and archive removed.
func (s *Service) Disable(ctx context.Context, user hosts.User, hostID string, conn Conn) (Config, error) {
	if err := s.ready(); err != nil {
		return Config{}, err
	}
	engine, ok := Engine(conn.Engine)
	if !ok || !conn.valid() {
		return Config{}, ErrInvalid
	}
	config, found, err := s.Store.Config(ctx, hostID, engine)
	if err != nil {
		return Config{}, err
	}
	if !found {
		return config, nil
	}
	var script string
	if engine == EnginePostgres {
		restart := false
		for _, name := range config.Set {
			if name == "archive_mode" || name == "wal_level" {
				restart = true
			}
		}
		script = postgresDisableScript(conn, config.Set, restart)
	} else {
		dynamic := []string{}
		for _, name := range config.Set {
			if name == "binlog_rows_query_log_events" || name == "binlog_annotate_row_events" {
				dynamic = append(dynamic, "SET GLOBAL "+name+" = OFF")
			}
		}
		script = mysqlDisableScript(conn, config.Restarted, dynamic)
	}
	if _, err := s.run(ctx, user, hostID, script, 5*time.Minute); err != nil {
		return Config{}, err
	}
	config.Enabled, config.Set, config.Restarted = false, nil, false
	config.Earliest, config.ArchiveBytes, config.Cursor, config.Error, config.BaseError = time.Time{}, 0, "", "", ""
	config.UpdatedAt = s.now()
	if err := s.Store.SaveConfig(ctx, config); err != nil {
		return Config{}, err
	}
	if err := s.Store.RemoveBases(ctx, hostID, engine, nil); err != nil {
		return Config{}, err
	}
	return config, nil
}

func (s *Service) baseInBackground(hostID, engine string, conn Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	defer cancel()
	if _, err := s.Base(ctx, hostID, engine, conn); err != nil {
		log.Printf("pitr: base backup of %s on %s: %v", engine, hostID, err)
	}
}

// Base takes a base backup now and prunes the old ones.
func (s *Service) Base(ctx context.Context, hostID, engine string, conn Conn) (Base, error) {
	if err := s.ready(); err != nil {
		return Base{}, err
	}
	key := "base:" + hostID + ":" + engine
	if !s.claim(key) {
		return Base{}, ErrBusy
	}
	defer s.release(key)
	config, _, err := s.Store.Config(ctx, hostID, engine)
	if err != nil {
		return Base{}, err
	}
	if !config.Enabled {
		return Base{}, ErrOff
	}
	now := s.now()
	stamp := stampOf(now)
	output, err := s.run(ctx, System, hostID, baseScript(conn, stamp), 2*time.Hour)
	if err != nil {
		// Try again in an hour rather than a day.
		reason, retry := errorText(err), now.Add(time.Hour-BaseEvery)
		_ = s.saveFields(ctx, config, func(fresh *Config) { fresh.BaseError, fresh.LastBase = reason, retry })
		return Base{}, err
	}
	base := Base{HostID: hostID, Engine: engine, Stamp: stamp, At: now}
	if value, ok := Line(output, "BYTES"); ok {
		base.Bytes = atoi64(value)
	}
	if engine == EnginePostgres {
		base.WAL, _ = Line(output, "WAL")
	} else {
		base.Databases = map[string]string{}
		for _, line := range Lines(output, "DB") {
			fields := strings.Fields(line)
			if len(fields) == 3 && ValidDatabase(fields[0]) {
				base.Databases[fields[0]] = fields[1] + " " + fields[2]
			}
		}
	}
	if err := s.Store.AddBase(ctx, base); err != nil {
		return Base{}, err
	}
	bases, err := s.Store.Bases(ctx, hostID, engine)
	if err != nil {
		return base, err
	}
	keep := Keep(bases, now)
	drop, kept, stamps := []string{}, []Base{}, []string{}
	for _, item := range bases {
		if keep[item.Stamp] {
			kept = append(kept, item)
			stamps = append(stamps, item.Stamp)
		} else {
			drop = append(drop, item.Stamp)
		}
	}
	oldestWAL := ""
	if len(kept) > 0 {
		oldestWAL = kept[len(kept)-1].WAL
	}
	archive := int64(-1)
	if pruned, err := s.run(ctx, System, hostID, pruneScript(engine, stamps, oldestWAL), 10*time.Minute); err == nil {
		_ = s.Store.RemoveBases(ctx, hostID, engine, drop)
		if value, ok := Line(pruned, "ARCHIVE"); ok {
			archive = atoi64(value)
		}
	}
	earliest := Earliest(kept)
	err = s.saveFields(ctx, config, func(fresh *Config) {
		fresh.LastBase, fresh.BaseError, fresh.Earliest = now, "", earliest
		if archive >= 0 {
			fresh.ArchiveBytes = archive
		}
	})
	return base, err
}

// saveFields re-reads a setting and saves it with change applied, so
// concurrent work does not undo each other.
func (s *Service) saveFields(ctx context.Context, config Config, change func(*Config)) error {
	fresh, _, err := s.Store.Config(ctx, config.HostID, config.Engine)
	if err != nil {
		return err
	}
	change(&fresh)
	fresh.UpdatedAt = s.now()
	return s.Store.SaveConfig(ctx, fresh)
}

func errorText(err error) string {
	text := err.Error()
	for _, prefix := range []string{ErrFailed.Error() + ": ", ErrUnsupported.Error() + ": "} {
		text = strings.TrimPrefix(text, prefix)
	}
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}

// RestoreRequest asks for a database as it was at At in a new database.
type RestoreRequest struct {
	HostID   string
	Engine   string
	Database string
	Name     string
	At       time.Time
	Username string
}

func newID() string {
	data := make([]byte, 8)
	_, _ = rand.Read(data)
	return hex.EncodeToString(data)
}

// StartRestore starts a restore job on the host.
func (s *Service) StartRestore(ctx context.Context, user hosts.User, conn Conn, request RestoreRequest) (Restore, error) {
	if err := s.ready(); err != nil {
		return Restore{}, err
	}
	engine, ok := Engine(request.Engine)
	if !ok || !conn.valid() || !ValidDatabase(request.Database) || request.At.IsZero() {
		return Restore{}, ErrInvalid
	}
	if request.Name == "" {
		request.Name = DefaultName(request.Database, request.At)
	}
	if !ValidName(request.Name) || request.Name == request.Database {
		return Restore{}, fmt.Errorf("%w: 新数据库名只能用字母、数字和下划线，且不能和原库同名", ErrInvalid)
	}
	now := s.now()
	if request.At.After(now) {
		return Restore{}, fmt.Errorf("%w: 不能恢复到将来的时间", ErrInvalid)
	}
	config, _, err := s.Store.Config(ctx, request.HostID, engine)
	if err != nil {
		return Restore{}, err
	}
	if !config.Enabled {
		return Restore{}, ErrOff
	}
	if !s.claim("restore:" + request.HostID) {
		return Restore{}, ErrBusy
	}
	defer s.release("restore:" + request.HostID)
	running, err := s.Store.Restores(ctx, request.HostID, true, 5)
	if err != nil {
		return Restore{}, err
	}
	if len(running) > 0 {
		return Restore{}, ErrBusy
	}
	bases, err := s.Store.Bases(ctx, request.HostID, engine)
	if err != nil {
		return Restore{}, err
	}
	base, ok := BaseFor(bases, engine, request.Database, request.At)
	if !ok {
		return Restore{}, ErrNoBase
	}
	plan := RestorePlan{ID: newID(), Database: request.Database, Name: request.Name, At: request.At.UTC().Truncate(time.Second), BaseDir: Root + "/" + engine + "/base/" + base.Stamp}
	if engine == EngineMySQL {
		fields := strings.Fields(base.Databases[request.Database])
		if len(fields) != 2 {
			return Restore{}, fmt.Errorf("%w: 这份基础备份没有记下 binlog 位置", ErrNoBase)
		}
		plan.StartFile, plan.StartPos = fields[0], fields[1]
	}
	restore := Restore{ID: plan.ID, HostID: request.HostID, Engine: engine, Database: request.Database, Name: request.Name, At: plan.At, Base: base.Stamp, State: RestoreRunning, UserID: user.ID, Username: request.Username, StartedAt: now}
	if _, err := s.run(ctx, user, request.HostID, restoreStartScript(conn, plan), 2*time.Minute); err != nil {
		return Restore{}, err
	}
	if err := s.Store.SaveRestore(ctx, restore); err != nil {
		return Restore{}, err
	}
	return restore, nil
}

// pollRestores checks running restores (of one host, or all).
func (s *Service) pollRestores(ctx context.Context, hostID string) {
	running, err := s.Store.Restores(ctx, hostID, true, 50)
	if err != nil {
		return
	}
	for _, restore := range running {
		if s.Online != nil && !s.Online(ctx, restore.HostID) {
			continue
		}
		output, err := s.Run(ctx, System, restore.HostID, restorePollScript(restore.ID), time.Minute)
		if err != nil {
			continue
		}
		now := s.now()
		switch {
		case hasLine(output, "DONE"):
			detail, _ := Line(output, "DONE")
			restore.State, restore.Message, restore.FinishedAt = RestoreDone, detail, &now
		case hasLine(output, "FAILED"):
			reason, _ := Line(output, "FAILED")
			restore.State, restore.Message, restore.FinishedAt = RestoreFailed, reason, &now
		case hasLine(output, "GONE"):
			restore.State, restore.Message, restore.FinishedAt = RestoreFailed, "任务在主机上不见了（主机可能重启过）", &now
		case now.Sub(restore.StartedAt) > 6*time.Hour:
			restore.State, restore.Message, restore.FinishedAt = RestoreFailed, "超过 6 小时没有完成", &now
		default:
			continue
		}
		_ = s.Store.SaveRestore(ctx, restore)
	}
}

func hasLine(output, name string) bool {
	_, ok := Line(output, name)
	return ok
}

// Loop takes bases, scans and checks restores until ctx ends.
func (s *Service) Loop(ctx context.Context) {
	if s.ready() != nil {
		return
	}
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.Tick(ctx)
		timer.Reset(time.Minute)
	}
}

// Tick does whatever is due.
func (s *Service) Tick(ctx context.Context) {
	s.pollRestores(ctx, "")
	configs, err := s.Store.Enabled(ctx)
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	for _, config := range configs {
		if s.Online != nil && !s.Online(ctx, config.HostID) {
			continue
		}
		key := "tick:" + config.HostID + ":" + config.Engine
		if !s.claim(key) {
			continue
		}
		wg.Add(1)
		go func(config Config) {
			defer wg.Done()
			defer s.release(key)
			s.due(ctx, config)
		}(config)
	}
	wg.Wait()
}

func (s *Service) due(ctx context.Context, config Config) {
	if s.Resolve == nil {
		return
	}
	conn, err := s.Resolve(ctx, config)
	if err != nil {
		_ = s.saveFields(ctx, config, func(fresh *Config) { fresh.Error = "保存的数据库连接不可用：" + err.Error() })
		return
	}
	now := s.now()
	if now.Sub(config.LastScan) >= ScanEvery-10*time.Second {
		if err := s.Scan(ctx, config, conn); err != nil {
			_ = s.saveFields(ctx, config, func(fresh *Config) { fresh.Error, fresh.LastScan = errorText(err), now })
		}
	}
	if now.Sub(config.LastBase) >= BaseEvery {
		if _, err := s.Base(ctx, config.HostID, config.Engine, conn); err != nil && !errors.Is(err, ErrBusy) {
			log.Printf("pitr: base backup of %s on %s: %v", config.Engine, config.HostID, err)
		}
	}
}

// pgCursor is where a PostgreSQL scan stopped.
type pgCursor struct {
	Inode  string           `json:"ino"`
	Offset int64            `json:"off"`
	Del    map[string]int64 `json:"del"`
}

// Scan reads the logs since the last scan and reports deletes.
func (s *Service) Scan(ctx context.Context, config Config, conn Conn) error {
	now := s.now()
	ignore := s.restoreTargets(ctx, config.HostID)
	if config.Engine == EnginePostgres {
		var cursor pgCursor
		first := config.Cursor == "" || json.Unmarshal([]byte(config.Cursor), &cursor) != nil
		offset := cursor.Offset
		if first {
			offset = -1
		}
		output, err := s.run(ctx, System, config.HostID, scanScript(conn, "", config.Audit, cursor.Inode, offset), 3*time.Minute)
		if err != nil {
			return err
		}
		next, findings := parsePostgresScan(output, cursor, first, config.HostID, now)
		data, _ := json.Marshal(next)
		s.report(ctx, findings, ignore)
		return s.saveFields(ctx, config, func(fresh *Config) { fresh.Cursor, fresh.LastScan, fresh.Error = string(data), now, "" })
	}
	output, err := s.run(ctx, System, config.HostID, scanScript(conn, config.Cursor, config.Audit, "", 0), 4*time.Minute)
	if err != nil {
		return err
	}
	cursor := config.Cursor
	if pos, ok := Line(output, "POS"); ok && len(strings.Fields(pos)) == 2 {
		cursor = pos
	}
	findings := parseMySQLScan(output, config.HostID, now)
	s.report(ctx, findings, ignore)
	return s.saveFields(ctx, config, func(fresh *Config) { fresh.Cursor, fresh.LastScan, fresh.Error = cursor, now, "" })
}

// restoreTargets are databases restores made lately (their replay is not
// a delete to report).
func (s *Service) restoreTargets(ctx context.Context, hostID string) map[string]bool {
	out := map[string]bool{}
	restores, err := s.Store.Restores(ctx, hostID, false, 50)
	if err != nil {
		return out
	}
	for _, restore := range restores {
		out[restore.Name] = true
	}
	return out
}

var systemSchemas = map[string]bool{"mysql": true, "sys": true, "information_schema": true, "performance_schema": true, "pg_catalog": true}

func (s *Service) report(ctx context.Context, findings []Finding, ignore map[string]bool) {
	if s.Found == nil {
		return
	}
	for _, finding := range findings {
		if ignore[finding.Database] || systemSchemas[finding.Database] {
			continue
		}
		s.Found(ctx, finding)
	}
}

// parseTime reads "@epoch[.frac]" or RFC 3339.
func parseTime(text string, fallback time.Time) time.Time {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "@") {
		value, err := strconv.ParseFloat(text[1:], 64)
		if err == nil && value > 0 {
			sec := int64(value)
			return time.Unix(sec, int64((value-float64(sec))*1e9)).UTC().Truncate(time.Millisecond)
		}
		return fallback
	}
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return at.UTC()
	}
	return fallback
}

var ddlTarget = regexp.MustCompile("(?i)^\\s*(?:DROP\\s+(?:TABLE|DATABASE|SCHEMA|VIEW)(?:\\s+IF\\s+EXISTS)?|TRUNCATE(?:\\s+TABLE)?)\\s+(.+?)\\s*(?:/\\*.*)?;?\\s*$")

// ddlTable is what a DROP or TRUNCATE names (first object, unquoted).
func ddlTable(statement string) string {
	match := ddlTarget.FindStringSubmatch(statement)
	if len(match) < 2 {
		return ""
	}
	target := strings.TrimSpace(match[1])
	if i := strings.IndexAny(target, ", ;("); i >= 0 {
		target = target[:i]
	}
	target = strings.NewReplacer("`", "", `"`, "").Replace(target)
	if len(target) > 120 {
		target = target[:120]
	}
	return target
}

func dropsDatabase(statement string) bool {
	upper := strings.ToUpper(strings.TrimSpace(statement))
	return strings.HasPrefix(upper, "DROP DATABASE") || strings.HasPrefix(upper, "DROP SCHEMA")
}

func parseMySQLScan(output, hostID string, now time.Time) []Finding {
	threads := map[string]string{}
	for _, line := range Lines(output, "THREAD") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			threads[fields[0]] = fields[1]
		}
	}
	session := func(finding *Finding) {
		if who := threads[finding.Thread]; who != "" {
			user, client, _ := strings.Cut(who, "@")
			if i := strings.LastIndex(client, ":"); i > 0 {
				client = client[:i]
			}
			finding.User, finding.Client, finding.Session = user, client, true
		}
	}
	out := []Finding{}
	for _, line := range Lines(output, "DDL") {
		parts := strings.SplitN(line, "|", 4)
		if len(parts) != 4 {
			continue
		}
		statement := strings.TrimSpace(parts[3])
		finding := Finding{HostID: hostID, Engine: EngineMySQL, Kind: FindDrop, At: parseTime(parts[0], now), Thread: parts[1], Database: parts[2], Statement: statement, Source: "binlog"}
		target := ddlTable(statement)
		if dropsDatabase(statement) {
			finding.Database, finding.Table = target, ""
		} else if db, table, ok := strings.Cut(target, "."); ok {
			finding.Database, finding.Table = db, table
		} else {
			finding.Table = target
		}
		session(&finding)
		out = append(out, finding)
	}
	for _, line := range Lines(output, "ROWS") {
		parts := strings.SplitN(line, "|", 5)
		if len(parts) != 5 {
			continue
		}
		db, table, _ := strings.Cut(parts[2], ".")
		finding := Finding{HostID: hostID, Engine: EngineMySQL, Kind: FindBulkDelete, At: parseTime(parts[0], now), Thread: parts[1], Database: db, Table: table, Rows: atoi64(parts[3]), Statement: strings.TrimSpace(parts[4]), Source: "binlog"}
		session(&finding)
		out = append(out, finding)
	}
	return out
}

// pgLogTime matches the timestamp a log line starts with.
var pgLogTime = regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(?:\.\d+)?)(?: [A-Za-z0-9+:-]+)?`)

func parsePostgresScan(output string, previous pgCursor, first bool, hostID string, now time.Time) (pgCursor, []Finding) {
	next := pgCursor{Inode: previous.Inode, Offset: previous.Offset, Del: map[string]int64{}}
	if text, ok := Line(output, "LOG"); ok {
		if fields := strings.Fields(text); len(fields) == 2 {
			next.Inode, next.Offset = fields[0], atoi64(fields[1])
		}
	}
	offset := time.Duration(0)
	if text, ok := Line(output, "LOGTZ"); ok {
		offset = time.Duration(atoi64(text)) * time.Second
	}
	out := []Finding{}
	if !first {
		for _, line := range Lines(output, "STMT") {
			out = append(out, parsePostgresStatement(line, hostID, offset, now))
		}
	}
	for _, line := range Lines(output, "DEL") {
		parts := strings.Split(line, "|")
		if len(parts) != 4 {
			continue
		}
		key := parts[0] + "|" + parts[1]
		deleted, live := atoi64(parts[2]), atoi64(parts[3])
		next.Del[key] = deleted
		before, seen := previous.Del[key]
		if first || !seen || deleted < before {
			continue
		}
		delta := deleted - before
		if delta >= BulkRows || delta >= NoWhereRows && live == 0 {
			out = append(out, Finding{HostID: hostID, Engine: EnginePostgres, Kind: FindBulkDelete, At: now, Database: parts[0], Table: parts[1], Rows: delta, Source: "stats"})
		}
	}
	return next, out
}

func parsePostgresStatement(line, hostID string, offset time.Duration, now time.Time) Finding {
	finding := Finding{HostID: hostID, Engine: EnginePostgres, Kind: FindDrop, At: now, Source: "log"}
	if match := pgLogTime.FindStringSubmatch(line); len(match) == 2 {
		if at, err := time.Parse("2006-01-02 15:04:05.999999999", match[1]); err == nil {
			finding.At = at.Add(-offset).UTC()
		}
	}
	head, statement, _ := strings.Cut(line, "statement:")
	finding.Statement = strings.TrimSpace(statement)
	if len(finding.Statement) > 300 {
		finding.Statement = finding.Statement[:300]
	}
	if i := strings.Index(head, "]"); i >= 0 {
		head = head[i+1:]
	}
	tokens := strings.Fields(head)
	for i, token := range tokens {
		if strings.HasSuffix(token, ":") {
			break
		}
		if user, db, ok := strings.Cut(token, "@"); ok && finding.User == "" {
			finding.User, finding.Database = user, db
			if i+1 < len(tokens) && !strings.HasSuffix(tokens[i+1], ":") {
				client := tokens[i+1]
				if j := strings.LastIndex(client, "("); j > 0 {
					client = client[:j]
				}
				if client != "[local]" {
					finding.Client = client
				} else {
					finding.Client = "local"
				}
			}
		}
	}
	target := ddlTable(finding.Statement)
	if dropsDatabase(finding.Statement) {
		finding.Database, finding.Table = target, ""
	} else {
		finding.Table = target
	}
	return finding
}

// Trialable is the trial kind of enabling: Capture keeps the configuration
// file as it was, Restore puts it back, restarts the database and marks
// the setting off.
type Trialable struct{ Service *Service }

type trialRef struct {
	Engine string `json:"engine"`
	Path   string `json:"path"`
	Unit   string `json:"unit"`
	Had    bool   `json:"had"`
	Data   string `json:"data,omitempty"`
}

func (Trialable) Kind() string         { return TrialKind }
func (Trialable) CutsConnection() bool { return false }

func (t Trialable) Capture(ctx context.Context, target trial.Target) (string, error) {
	engine, path, ok := strings.Cut(target.Object, "|")
	if !ok || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\n\x00") {
		return "", ErrInvalid
	}
	output, err := t.Service.run(ctx, System, target.HostID, "f="+quote(path)+"\necho\nif [ -f \"$f\" ]; then printf '@@HAD %s\\n' \"$(base64 < \"$f\" | tr -d '\\n')\"; fi\necho '@@OK'\n", time.Minute)
	if err != nil {
		return "", err
	}
	ref := trialRef{Engine: engine, Path: path, Unit: target.Service}
	if data, ok := Line(output, "HAD"); ok {
		ref.Had, ref.Data = true, data
	}
	raw, _ := json.Marshal(ref)
	return string(raw), nil
}

func (t Trialable) Restore(ctx context.Context, target trial.Target, raw string) error {
	var ref trialRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil || ref.Path == "" {
		return errors.New("the saved copy is unreadable")
	}
	script := "f=" + quote(ref.Path) + "\n"
	if ref.Had {
		script += "printf %s " + quote(ref.Data) + " | base64 -d > \"$f\" || { echo '@@FAILED could not write the file back'; exit 0; }\n"
	} else {
		script += "rm -f \"$f\"\n"
	}
	if ref.Unit != "" {
		script += "systemctl restart " + quote(ref.Unit) + " || echo '@@FAILED the file is back but the database did not restart'\n"
	}
	script += "echo '@@OK'\n"
	if _, err := t.Service.run(ctx, System, target.HostID, script, 3*time.Minute); err != nil {
		return err
	}
	if store := t.Service.Store; store != nil {
		if config, found, err := store.Config(ctx, target.HostID, ref.Engine); err == nil && found {
			config.Enabled, config.Set, config.Restarted = false, nil, false
			config.Error = "开启后数据库在试用期内出了问题，已恢复原来的配置"
			config.UpdatedAt = t.Service.now()
			_ = store.SaveConfig(ctx, config)
		}
	}
	return nil
}

func (Trialable) Signals(target trial.Target, _ string) healthwatch.Spec {
	label := target.Label
	if label == "" {
		label = target.Service
	}
	signal := healthwatch.ServiceActive(label)
	signal.Name = "active:" + target.Service
	return healthwatch.Spec{Target: healthwatch.Target{Kind: "host", HostID: target.HostID}, Signals: []healthwatch.Signal{signal}}
}
