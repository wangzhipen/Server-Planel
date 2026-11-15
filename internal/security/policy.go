package security

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Policies are versioned. Saving a policy creates a new version; applying a
// version to hosts runs as a batch, and each host records which version it
// has, whether it was verified, and why it failed.

// SSHPolicy is the managed subset of sshd settings.
type SSHPolicy struct {
	PermitRootLogin        string `json:"permitRootLogin"` // yes | prohibit-password | no
	PasswordAuthentication bool   `json:"passwordAuthentication"`
	MaxAuthTries           int    `json:"maxAuthTries"`
	X11Forwarding          bool   `json:"x11Forwarding"`
	ClientAliveInterval    int    `json:"clientAliveInterval"` // seconds, 0 = off
}

func DefaultSSHPolicy() SSHPolicy {
	return SSHPolicy{PermitRootLogin: "prohibit-password", PasswordAuthentication: true, MaxAuthTries: 4, X11Forwarding: false, ClientAliveInterval: 300}
}

func (p SSHPolicy) Validate() error {
	if p.PermitRootLogin != "yes" && p.PermitRootLogin != "prohibit-password" && p.PermitRootLogin != "no" {
		return fmt.Errorf("%w: permitRootLogin", ErrInvalid)
	}
	if p.MaxAuthTries < 1 || p.MaxAuthTries > 10 || p.ClientAliveInterval < 0 || p.ClientAliveInterval > 3600 {
		return fmt.Errorf("%w: maxAuthTries 1–10, clientAliveInterval 0–3600", ErrInvalid)
	}
	return nil
}

// Directives are the sshd lines the policy writes; PermitEmptyPasswords is
// always no.
func (p SSHPolicy) Directives() map[string]string {
	yesNo := func(value bool) string {
		if value {
			return "yes"
		}
		return "no"
	}
	return map[string]string{
		"permitrootlogin":        p.PermitRootLogin,
		"passwordauthentication": yesNo(p.PasswordAuthentication),
		"permitemptypasswords":   "no",
		"maxauthtries":           fmt.Sprint(p.MaxAuthTries),
		"x11forwarding":          yesNo(p.X11Forwarding),
		"clientaliveinterval":    fmt.Sprint(p.ClientAliveInterval),
	}
}

var sshDirectiveOrder = []struct{ key, name string }{
	{"permitrootlogin", "PermitRootLogin"}, {"passwordauthentication", "PasswordAuthentication"}, {"permitemptypasswords", "PermitEmptyPasswords"},
	{"maxauthtries", "MaxAuthTries"}, {"x11forwarding", "X11Forwarding"}, {"clientaliveinterval", "ClientAliveInterval"},
}

// PolicyVersion is one saved version of a policy.
type PolicyVersion struct {
	Kind      string          `json:"kind"`
	Version   int             `json:"version"`
	Content   json.RawMessage `json:"content"`
	Note      string          `json:"note"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt time.Time       `json:"createdAt"`
}

// PolicyHostState is a host's result for a policy kind.
type PolicyHostState struct {
	HostID    string    `json:"hostId"`
	Kind      string    `json:"kind"`
	Version   int       `json:"version"`
	Status    string    `json:"status"` // applied | failed | rolled_back
	Message   string    `json:"message"`
	AppliedAt time.Time `json:"appliedAt"`
	// PreviousVersion is the version applied before this one (history), 0 when none.
	PreviousVersion int `json:"previousVersion,omitempty"`
}

func ensurePolicySchema(ctx context.Context, db *sql.DB) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS security_policies (kind TEXT NOT NULL, version INTEGER NOT NULL, content TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, PRIMARY KEY(kind, version))`,
		`CREATE TABLE IF NOT EXISTS security_policy_hosts (host_id TEXT NOT NULL, kind TEXT NOT NULL, version INTEGER NOT NULL, status TEXT NOT NULL, message TEXT NOT NULL DEFAULT '', applied_at TEXT NOT NULL, PRIMARY KEY(host_id, kind))`,
		`CREATE TABLE IF NOT EXISTS security_policy_history (host_id TEXT NOT NULL, kind TEXT NOT NULL, version INTEGER NOT NULL, applied_at TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SavePolicy(ctx context.Context, kind string, content any, note, by string, at time.Time) (PolicyVersion, error) {
	data, err := json.Marshal(content)
	if err != nil {
		return PolicyVersion{}, err
	}
	var latest int
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM security_policies WHERE kind=?`, kind).Scan(&latest); err != nil {
		return PolicyVersion{}, err
	}
	version := PolicyVersion{Kind: kind, Version: latest + 1, Content: data, Note: clip(note, 300), CreatedBy: by, CreatedAt: at}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO security_policies (kind,version,content,note,created_by,created_at) VALUES (?,?,?,?,?,?)`, kind, version.Version, string(data), version.Note, by, formatTime(at))
	return version, err
}

func (s *Store) Policies(ctx context.Context, kind string) ([]PolicyVersion, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT kind,version,content,note,created_by,created_at FROM security_policies WHERE kind=? ORDER BY version DESC LIMIT 50`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []PolicyVersion{}
	for rows.Next() {
		var version PolicyVersion
		var content, created string
		if err := rows.Scan(&version.Kind, &version.Version, &content, &version.Note, &version.CreatedBy, &created); err != nil {
			return nil, err
		}
		version.Content, version.CreatedAt = json.RawMessage(content), parseTime(created)
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

func (s *Store) Policy(ctx context.Context, kind string, version int) (PolicyVersion, error) {
	var item PolicyVersion
	var content, created string
	err := s.DB.QueryRowContext(ctx, `SELECT kind,version,content,note,created_by,created_at FROM security_policies WHERE kind=? AND version=?`, kind, version).Scan(&item.Kind, &item.Version, &content, &item.Note, &item.CreatedBy, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return PolicyVersion{}, ErrNotFound
	}
	item.Content, item.CreatedAt = json.RawMessage(content), parseTime(created)
	return item, err
}

func (s *Store) SetPolicyHost(ctx context.Context, state PolicyHostState) error {
	if err := s.recordPolicyHistory(ctx, state); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM security_policy_hosts WHERE host_id=? AND kind=?`, state.HostID, state.Kind); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO security_policy_hosts (host_id,kind,version,status,message,applied_at) VALUES (?,?,?,?,?,?)`, state.HostID, state.Kind, state.Version, state.Status, clip(state.Message, 1000), formatTime(state.AppliedAt))
	return err
}

func (s *Store) PolicyHosts(ctx context.Context, kind string) ([]PolicyHostState, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT host_id,kind,version,status,message,applied_at FROM security_policy_hosts WHERE kind=?`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := []PolicyHostState{}
	for rows.Next() {
		var state PolicyHostState
		var applied string
		if err := rows.Scan(&state.HostID, &state.Kind, &state.Version, &state.Status, &state.Message, &applied); err != nil {
			return nil, err
		}
		state.AppliedAt = parseTime(applied)
		states = append(states, state)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for index := range states {
		if states[index].Status == "applied" && states[index].Version > 0 {
			states[index].PreviousVersion = s.previousPolicyVersion(ctx, states[index].HostID, kind, states[index].Version)
		}
	}
	return states, nil
}

// SaveSSHPolicy validates and stores a new version.
func (s *Service) SaveSSHPolicy(ctx context.Context, policy SSHPolicy, note, by string) (PolicyVersion, error) {
	if err := policy.Validate(); err != nil {
		return PolicyVersion{}, err
	}
	return s.Store.SavePolicy(ctx, "ssh", policy, note, by, s.now())
}

func (s *Service) sshPolicyVersion(ctx context.Context, version int) (SSHPolicy, error) {
	item, err := s.Store.Policy(ctx, "ssh", version)
	if err != nil {
		return SSHPolicy{}, err
	}
	var policy SSHPolicy
	if err := json.Unmarshal(item.Content, &policy); err != nil {
		return SSHPolicy{}, err
	}
	return policy, policy.Validate()
}

// PolicyChange is one setting that applying a policy would change.
type PolicyChange struct {
	Setting string `json:"setting"`
	Current string `json:"current"`
	Target  string `json:"target"`
}

// PreviewSSHPolicy compares a version with the host's last SSH report and
// says whether it can be applied safely.
func (s *Service) PreviewSSHPolicy(ctx context.Context, hostID string, version int) ([]PolicyChange, []string, error) {
	policy, err := s.sshPolicyVersion(ctx, version)
	if err != nil {
		return nil, nil, err
	}
	raw, _, err := s.Store.Report(ctx, hostID, "ssh")
	if err != nil {
		return nil, []string{"还没有这台主机的 SSH 检查结果，请先执行「SSH 与登录安全检查」。"}, nil
	}
	var report SSHReport
	_ = json.Unmarshal(raw, &report)
	changes := []PolicyChange{}
	for _, item := range sshDirectiveOrder {
		target := policy.Directives()[item.key]
		if current := normalizeSSHValue(report.Settings[item.key]); current != target {
			changes = append(changes, PolicyChange{Setting: item.name, Current: current, Target: target})
		}
	}
	return changes, s.sshPolicyBlockers(ctx, hostID, policy, report), nil
}

// sshPolicyBlockers lists reasons a policy would lock people (or the panel)
// out of the host.
func (s *Service) sshPolicyBlockers(ctx context.Context, hostID string, policy SSHPolicy, report SSHReport) []string {
	blockers := []string{}
	if !sshLoginRemains(policy, report.Keys) {
		current := SSHPolicy{PermitRootLogin: normalizeSSHValue(report.Settings["permitrootlogin"]), PasswordAuthentication: normalizeSSHValue(report.Settings["passwordauthentication"]) != "no"}
		if !policy.PasswordAuthentication {
			blockers = append(blockers, "应用后没有任何账号能用登录密钥通过 SSH 登录（关闭了密码登录，且可登录的账号都没有配置密钥）。")
		} else if sshLoginRemains(current, report.Keys) { // otherwise this policy is not what locks people out
			blockers = append(blockers, "这台主机只有 root 能登录，这个策略不允许 root 用密码登录；root 也没有登录密钥，应用后将无法通过 SSH 登录。")
		}
	}
	if s.hostMode(ctx, hostID) != "agent" {
		current := report.Settings
		if policy.Directives()["passwordauthentication"] != normalizeSSHValue(current["passwordauthentication"]) || policy.PermitRootLogin != normalizeSSHValue(current["permitrootlogin"]) {
			blockers = append(blockers, "面板通过 SSH 直连这台主机，修改 root 登录或密码登录可能切断面板自身的连接；请保持这两项不变，或改用 Agent 接入后再修改。")
		}
	}
	return blockers
}

// sshLoginRemains reports whether some account can still log in under a
// policy. keys holds the accounts with a login shell and their key counts; an
// empty map means the host did not report accounts, so only a policy with no
// password login is judged.
func sshLoginRemains(policy SSHPolicy, keys map[string]int) bool {
	if len(keys) == 0 {
		return policy.PasswordAuthentication
	}
	for account, count := range keys {
		root := account == "root"
		if root && policy.PermitRootLogin == "no" {
			continue
		}
		if count > 0 {
			return true
		}
		if policy.PasswordAuthentication && (!root || policy.PermitRootLogin == "yes") {
			return true
		}
	}
	return false
}

func (s *Service) hostMode(ctx context.Context, hostID string) string {
	if s.Hosts != nil {
		for _, host := range s.Hosts(ctx) {
			if host.ID == hostID {
				return host.Mode
			}
		}
	}
	return ""
}

// sshApplyScript writes the policy as a managed block at the top of
// sshd_config (sshd uses the first value it reads, so the block wins over
// later lines and Include files), validates it with sshd -t, reloads and
// checks the effective values. A host-side timer restores the backup unless
// the panel confirms within the window from a fresh connection.
func sshApplyScript(token string, policy SSHPolicy) (string, error) {
	if !jobIDPattern.MatchString(token) || policy.Validate() != nil {
		return "", ErrInvalid
	}
	var block, expect strings.Builder
	block.WriteString("# BEGIN server-panel policy (managed by Server Panel Security Center)\n")
	directives := policy.Directives()
	for _, item := range sshDirectiveOrder {
		fmt.Fprintf(&block, "%s %s\n", item.name, directives[item.key])
		fmt.Fprintf(&expect, "%s %s\n", item.key, directives[item.key])
	}
	block.WriteString("# END server-panel policy\n")
	return asRoot(fmt.Sprintf(`C=/etc/ssh/sshd_config; B=%s/ssh-%s
command -v sshd >/dev/null 2>&1 || { echo "__FAILED__ sshd not found"; exit 1; }
mkdir -p %s && cp -p "$C" "$B" || { echo "__FAILED__ backup"; exit 1; }
T=$(mktemp); printf '%%s' %s > "$T"
awk '/^# BEGIN server-panel policy/{skip=1} !skip{print} /^# END server-panel policy/{skip=0}' "$B" >> "$T"
cat "$T" > "$C"; rm -f "$T"
reload() { systemctl reload sshd 2>/dev/null || systemctl reload ssh 2>/dev/null || kill -HUP "$(cat /var/run/sshd.pid 2>/dev/null)" 2>/dev/null; }
if ! sshd -t 2>"$B.err"; then cat "$B" > "$C"; echo "__FAILED__ sshd -t: $(head -c 300 "$B.err")"; exit 1; fi
nohup setsid sh -c 'sleep 120; [ -f "$0.ok" ] || { cat "$0" > /etc/ssh/sshd_config; systemctl reload sshd 2>/dev/null || systemctl reload ssh 2>/dev/null; echo rolled-back > "$0.rb"; }' "$B" >/dev/null 2>&1 &
reload; sleep 1
E=%s; bad=""
for line in $(printf '%%s' "$E" | tr ' ' '='); do k=${line%%%%=*}; v=${line#*=}; g=$(sshd -T 2>/dev/null | awk -v k="$k" '$1==k{print $2; exit}'); [ "$g" = without-password ] && g=prohibit-password; [ "$g" = "$v" ] || bad="$bad $k"; done
if [ -n "$bad" ]; then cat "$B" > "$C"; reload; touch "$B.ok"; echo "__FAILED__ not effective:$bad"; exit 1; fi
echo __PENDING__`, workDir, token, workDir, shellQuote(block.String()), shellQuote(expect.String()))), nil
}

func sshConfirmScript(token string) (string, error) {
	if !jobIDPattern.MatchString(token) {
		return "", ErrInvalid
	}
	return asRoot(fmt.Sprintf(`B=%s/ssh-%s; [ -f "$B.rb" ] && { echo __ROLLEDBACK__; exit 1; }; touch "$B.ok" && echo __CONFIRMED__`, workDir, token)), nil
}

// ApplySSHPolicy applies one version to one host with verification and the
// confirm-or-roll-back window.
func (s *Service) ApplySSHPolicy(ctx context.Context, hostID string, version int) (string, error) {
	policy, err := s.sshPolicyVersion(ctx, version)
	if err != nil {
		return "", err
	}
	// Always start from fresh facts: the lockout checks need current keys.
	report, err := s.CollectSSH(ctx, hostID)
	if err != nil {
		return "", err
	}
	record := func(status, message string) {
		_ = s.Store.SetPolicyHost(ctx, PolicyHostState{HostID: hostID, Kind: "ssh", Version: version, Status: status, Message: message, AppliedAt: s.now()})
	}
	if blockers := s.sshPolicyBlockers(ctx, hostID, policy, report); len(blockers) > 0 {
		message := "未执行：" + strings.Join(blockers, " ")
		record("failed", message)
		return "", errors.New(message)
	}
	token := "ssh-" + newID()
	script, err := sshApplyScript(token, policy)
	if err != nil {
		return "", err
	}
	output, _, err := s.run(ctx, hostID, script, 90*time.Second)
	if err != nil {
		record("failed", err.Error())
		return "", err
	}
	if !strings.Contains(output, "__PENDING__") {
		message := strings.TrimSpace(output)
		if index := strings.Index(message, "__FAILED__"); index >= 0 {
			message = strings.TrimSpace(message[index+len("__FAILED__"):])
		}
		record("failed", "已恢复原配置："+clip(message, 400))
		return "", fmt.Errorf("the policy was not applied and the previous configuration is in place: %s", clip(message, 300))
	}
	// Confirm over a new session: if the host is still reachable after the
	// reload the change is kept; otherwise its timer restores the backup.
	confirm, _ := sshConfirmScript(token)
	output, _, err = s.run(ctx, hostID, confirm, 60*time.Second)
	if err != nil || !strings.Contains(output, "__CONFIRMED__") {
		record("rolled_back", "应用后无法确认连接，主机将在 2 分钟内自动恢复原配置")
		return "", errors.New("could not confirm the host after the change; it restores the previous configuration within 2 minutes")
	}
	_, _ = s.CollectSSH(ctx, hostID)
	// Over an Agent the confirmation above never touched SSH.
	if s.hostMode(ctx, hostID) == "agent" {
		record("applied", "已生效。面板经 Agent 连接这台主机，没有实际走 SSH 验证，请新开一个 SSH 窗口试登录一次")
		return fmt.Sprintf("SSH 策略 v%d 已生效。这台主机经 Agent 连接，面板的确认不经过 SSH，请保留当前窗口并新开一个 SSH 窗口试登录；登录不了可以从面板终端改回", version), nil
	}
	record("applied", "已生效并验证")
	return fmt.Sprintf("SSH 策略 v%d 已生效并验证", version), nil
}

// normalizeSSHValue maps OpenSSH spellings that differ between versions.
func normalizeSSHValue(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "without-password" {
		return "prohibit-password"
	}
	return value
}

// rootLoginOrder ranks PermitRootLogin from the strictest.
var rootLoginOrder = map[string]int{"no": 0, "forced-commands-only": 1, "prohibit-password": 2, "without-password": 2, "yes": 3}

// SSHLoosening names the changes in an SSH preview that weaken the host's
// current settings. Applying an older version silently turned
// PermitRootLogin prohibit-password into yes (found in acceptance, r390).
func SSHLoosening(changes []PolicyChange) []string {
	warnings := []string{}
	for _, change := range changes {
		current, target := strings.ToLower(change.Current), strings.ToLower(change.Target)
		switch change.Setting {
		case "PermitRootLogin":
			from, known := rootLoginOrder[current]
			if to, ok := rootLoginOrder[target]; ok && known && to > from {
				warnings = append(warnings, "安全降级：PermitRootLogin 从 "+change.Current+" 改为 "+change.Target+"，root 登录会更宽松。")
			}
		case "PasswordAuthentication", "X11Forwarding":
			if current == "no" && target == "yes" {
				warnings = append(warnings, "安全降级："+change.Setting+" 从 no 改为 yes。")
			}
		case "MaxAuthTries":
			from, errFrom := strconv.Atoi(current)
			to, errTo := strconv.Atoi(target)
			if errFrom == nil && errTo == nil && to > from {
				warnings = append(warnings, "安全降级：MaxAuthTries 从 "+change.Current+" 提高到 "+change.Target+"，允许更多次登录尝试。")
			}
		}
	}
	return warnings
}
