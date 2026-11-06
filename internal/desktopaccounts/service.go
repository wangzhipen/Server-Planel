// Package desktopaccounts manages the local accounts used to sign in to a
// host's remote desktop: create, change the password, delete and test them.
// Linux hosts are driven over the host execution channel (only a SHA-512
// crypt hash ever leaves the panel); Windows hosts through the Agent's
// "desktop" operation. Only accounts the panel created (tagged
// "server-panel-desktop") can be changed or deleted; any login account can
// be tested.
package desktopaccounts

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
)

var (
	ErrInvalid     = errors.New("invalid desktop account request")
	ErrUnavailable = errors.New("desktop accounts are unavailable on this host")
)

type userError struct{ msg string }

func (e *userError) Error() string        { return e.msg }
func (e *userError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error { return &userError{fmt.Sprintf(format, args...)} }

const tag = operations.DesktopAccountTag

var linuxUserPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// Runner runs a POSIX shell script on a managed host.
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)

// WindowsOperation runs one Agent "desktop" operation and returns its output.
type WindowsOperation func(ctx context.Context, hostID string, request protocol.OperationRequest) (string, error)

type Service struct {
	Runner  Runner
	Windows WindowsOperation
	// Platform reports the detected OS. Unknown identity cannot safely select
	// Linux account-management scripts on an unregistered Windows host.
	Platform func(ctx context.Context, hostID string) (string, error)
}

type Account struct {
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	Managed     bool   `json:"managed"`
	RemoteGroup bool   `json:"remoteGroup,omitempty"`
}

type Overview struct {
	Platform string    `json:"platform"`
	Edition  string    `json:"edition,omitempty"`
	RDPOff   bool      `json:"rdpOff,omitempty"`
	Accounts []Account `json:"accounts"`
	// Desktop describes the Linux desktop session environment.
	Desktop *Desktop `json:"desktop,omitempty"`
}

type TestResult struct {
	Valid   bool   `json:"valid"`
	Message string `json:"message"`
}

func (s *Service) windows(ctx context.Context, hostID string) (bool, error) {
	if s == nil || s.Platform == nil {
		return false, ErrUnavailable
	}
	platform, err := s.Platform(ctx, hostID)
	if err != nil {
		return false, err
	}
	if value := strings.TrimSpace(strings.ToLower(platform)); value == "" || value == "unknown" {
		return false, ErrUnavailable
	}
	isWindows := strings.Contains(strings.ToLower(platform), "windows")
	if isWindows && s.Windows == nil || !isWindows && s.Runner == nil {
		return false, ErrUnavailable
	}
	return isWindows, nil
}

func asRoot(script string) string {
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(script)) + `' | base64 -d | $S sh`
}

func (s *Service) linux(ctx context.Context, hostID, script string) (string, error) {
	output, _, err := s.Runner(ctx, hostID, asRoot(script), 60*time.Second)
	if err != nil {
		return output, err
	}
	if index := strings.Index(output, "__FAILED__"); index >= 0 {
		return output, errors.New(linuxFailure(strings.TrimSpace(strings.SplitN(output[index+len("__FAILED__"):], "\n", 2)[0])))
	}
	return output, nil
}

func linuxFailure(reason string) string {
	switch {
	case strings.HasPrefix(reason, "exists"):
		return "账号已存在"
	case strings.HasPrefix(reason, "missing"):
		return "账号不存在"
	case strings.HasPrefix(reason, "not managed"):
		return "这个账号不是面板创建的，面板不会修改或删除它"
	case strings.HasPrefix(reason, "root"):
		return "需要 root 权限（Agent 或 SSH 账号无法提权）"
	}
	return "主机操作失败：" + reason
}

func (s *Service) windowsRun(ctx context.Context, hostID string, request protocol.OperationRequest) (string, error) {
	request.Area, request.Confirm = "desktop", true
	output, err := s.Windows(ctx, hostID, request)
	if err != nil {
		return output, windowsFailure(output, err)
	}
	return output, nil
}

func windowsFailure(output string, err error) error {
	text := strings.ToLower(output + " " + err.Error())
	switch {
	case strings.Contains(text, "already exists"):
		return invalid("账号已存在")
	case strings.Contains(text, "not created by the panel"):
		return invalid("这个账号不是面板创建的，面板不会修改或删除它")
	case strings.Contains(text, "password does not meet") || strings.Contains(text, "invalidpasswordexception") || strings.Contains(text, "密码不满足"):
		return invalid("密码不符合 Windows 密码策略（通常需要 8 位以上，并包含大写、小写、数字、符号中的三类）")
	case strings.Contains(text, "was not found") || strings.Contains(text, "usernotfound"):
		return invalid("账号不存在")
	case strings.Contains(text, "operation request is invalid") || strings.Contains(text, "operation is invalid"):
		return errors.New("这台主机的 Agent 版本过旧，请先在安全中心升级 Agent")
	}
	return err
}

// List returns the host's login accounts, marking the ones the panel manages.
func (s *Service) List(ctx context.Context, hostID string) (Overview, error) {
	isWindows, err := s.windows(ctx, hostID)
	if err != nil {
		return Overview{}, err
	}
	if isWindows {
		output, err := s.windowsRun(ctx, hostID, protocol.OperationRequest{Action: "accounts"})
		if err != nil {
			return Overview{}, err
		}
		overview := parseWindowsAccounts(output)
		// The registry product name the Agent reports ("Windows 10 Home
		// China") is never garbled by the console code page, unlike the
		// localized caption an older Agent's PowerShell prints.
		if platform, err := s.Platform(ctx, hostID); err == nil && strings.Contains(strings.ToLower(platform), "windows ") {
			overview.Edition = platform
		}
		return overview, nil
	}
	output, err := s.linux(ctx, hostID, `getent passwd | awk -F: -v t=`+tag+` '($3 >= 1000 && $3 < 60000 && $7 !~ /(nologin|false)$/) || $5 == t { print $1 ":" $5 }' | while IFS=: read -r n c; do
  h=$(getent shadow "$n" 2>/dev/null | cut -d: -f2); [ -n "$h" ] || [ "$(id -u)" = 0 ] || { echo "__FAILED__ root"; exit 1; }
  case "$h" in '!'*|'*'*) e=0 ;; *) e=1 ;; esac
  m=0; [ "$c" = "`+tag+`" ] && m=1
  printf 'user|%s|%s|%s\n' "$n" "$e" "$m"
done
`+desktopProbe)
	if err != nil {
		return Overview{}, err
	}
	overview := Overview{Platform: "linux", Accounts: []Account{}, Desktop: parseDesktop(output)}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "|")
		if len(fields) == 4 && fields[0] == "user" && linuxUserPattern.MatchString(fields[1]) {
			overview.Accounts = append(overview.Accounts, Account{Name: fields[1], Enabled: fields[2] == "1", Managed: fields[3] == "1"})
		}
	}
	return overview, nil
}

func parseWindowsAccounts(output string) Overview {
	overview := Overview{Platform: "windows", Accounts: []Account{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "|")
		switch {
		case len(fields) == 3 && fields[0] == "host":
			overview.Edition, overview.RDPOff = fields[1], fields[2] == "1"
		case len(fields) == 5 && fields[0] == "user":
			name := fields[1]
			if !operations.IsDesktopAccountName(name) {
				continue
			}
			overview.Accounts = append(overview.Accounts, Account{Name: name, Enabled: strings.EqualFold(fields[2], "true"), Managed: strings.EqualFold(fields[3], "true"), RemoteGroup: strings.EqualFold(fields[4], "true")})
		}
	}
	return overview
}

func checkPassword(password string, windows bool) error {
	if len(password) < 8 || len(password) > 64 {
		return invalid("密码需为 8–64 个字符")
	}
	if strings.ContainsAny(password, "\r\n\x00") {
		return invalid("密码不能包含换行")
	}
	if windows {
		classes := 0
		for _, set := range []string{"abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789"} {
			if strings.ContainsAny(password, set) {
				classes++
			}
		}
		if strings.IndexFunc(password, func(r rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", r)
		}) >= 0 {
			classes++
		}
		if classes < 3 {
			return invalid("Windows 要求密码包含大写、小写、数字、符号中的至少三类")
		}
	}
	return nil
}

func (s *Service) checkName(name string, windows bool) error {
	if windows {
		if !operations.IsDesktopAccountName(name) {
			return invalid("用户名需为 1–20 个字母、数字或 . _ -，且不能是系统内置账号")
		}
		return nil
	}
	if !linuxUserPattern.MatchString(name) || name == "root" {
		return invalid("用户名需以小写字母开头，只含小写字母、数字、_ 和 -，最长 32 位")
	}
	return nil
}

// ownedLinux fails unless the account exists and was created by the panel.
const ownedLinux = `c=$(getent passwd "$N" | cut -d: -f5); [ -n "$(getent passwd "$N")" ] || { echo "__FAILED__ missing"; exit 1; }
[ "$c" = "` + tag + `" ] || { echo "__FAILED__ not managed"; exit 1; }
`

// Create adds a desktop account (Windows: also to Remote Desktop Users).
func (s *Service) Create(ctx context.Context, hostID, name, password string) error {
	isWindows, err := s.windows(ctx, hostID)
	if err != nil {
		return err
	}
	if err := s.checkName(name, isWindows); err != nil {
		return err
	}
	if err := checkPassword(password, isWindows); err != nil {
		return err
	}
	if isWindows {
		_, err := s.windowsRun(ctx, hostID, protocol.OperationRequest{Action: "account_create", Name: name, Secret: password})
		return err
	}
	_, err = s.linux(ctx, hostID, `N='`+name+`'
[ "$(id -u)" = 0 ] || { echo "__FAILED__ root"; exit 1; }
getent passwd "$N" >/dev/null && { echo "__FAILED__ exists"; exit 1; }
useradd -m -s /bin/bash -c '`+tag+`' "$N" || { echo "__FAILED__ useradd"; exit 1; }
usermod -p '`+HashPassword(password)+`' "$N" || { userdel -r "$N" 2>/dev/null; echo "__FAILED__ usermod"; exit 1; }
H=$(getent passwd "$N" | cut -d: -f6)
# xrdp starts what the account's .xsession runs.
`+sessionFunction+`[ -e "$H/.xsession" ] || write_session "$N" "$H"
echo __OK__`)
	return err
}

// SetPassword changes the password of a panel-created account.
func (s *Service) SetPassword(ctx context.Context, hostID, name, password string) error {
	isWindows, err := s.windows(ctx, hostID)
	if err != nil {
		return err
	}
	if err := s.checkName(name, isWindows); err != nil {
		return err
	}
	if err := checkPassword(password, isWindows); err != nil {
		return err
	}
	if isWindows {
		_, err := s.windowsRun(ctx, hostID, protocol.OperationRequest{Action: "account_password", Name: name, Secret: password})
		return err
	}
	_, err = s.linux(ctx, hostID, `N='`+name+`'
`+ownedLinux+`usermod -p '`+HashPassword(password)+`' "$N" && echo __OK__`)
	return err
}

// Delete removes a panel-created account (on Linux with its home folder).
func (s *Service) Delete(ctx context.Context, hostID, name string) error {
	isWindows, err := s.windows(ctx, hostID)
	if err != nil {
		return err
	}
	if err := s.checkName(name, isWindows); err != nil {
		return err
	}
	if isWindows {
		_, err := s.windowsRun(ctx, hostID, protocol.OperationRequest{Action: "account_delete", Name: name})
		return err
	}
	_, err = s.linux(ctx, hostID, `N='`+name+`'
`+ownedLinux+`pkill -KILL -u "$N" 2>/dev/null; sleep 1
userdel -r "$N" 2>/dev/null || userdel "$N" || { echo "__FAILED__ userdel"; exit 1; }
echo __OK__`)
	return err
}

// EnableRDP turns on Remote Desktop on a Windows edition that has it.
func (s *Service) EnableRDP(ctx context.Context, hostID string) error {
	isWindows, err := s.windows(ctx, hostID)
	if err != nil {
		return err
	}
	if !isWindows {
		return invalid("只有 Windows 主机需要开启远程桌面服务")
	}
	_, err = s.windowsRun(ctx, hostID, protocol.OperationRequest{Action: "rdp_enable"})
	return err
}

// Test checks a user name and password against the host's own accounts.
func (s *Service) Test(ctx context.Context, hostID, name, password string) (TestResult, error) {
	isWindows, err := s.windows(ctx, hostID)
	if err != nil {
		return TestResult{}, err
	}
	if err := s.checkName(name, isWindows); err != nil {
		return TestResult{}, err
	}
	if password == "" || len(password) > 128 || strings.ContainsAny(password, "\r\n\x00") {
		return TestResult{}, invalid("请输入密码")
	}
	if isWindows {
		output, err := s.windowsRun(ctx, hostID, protocol.OperationRequest{Action: "account_test", Name: name, Secret: password})
		if err != nil {
			return TestResult{}, err
		}
		switch {
		case strings.Contains(output, "__VALID__") && strings.Contains(output, "__RDPGROUP__"):
			return TestResult{Valid: true, Message: "账号和密码正确，可以用它登录远程桌面"}, nil
		case strings.Contains(output, "__VALID__") && strings.Contains(output, "__NORDPGROUP__"):
			return TestResult{Valid: true, Message: "账号和密码正确，可以在 Windows 登录界面用它登录"}, nil
		case strings.Contains(output, "__VALID__"):
			return TestResult{Valid: true, Message: "账号和密码正确；该账号不在“远程桌面用户”组，RDP 登录可能被拒绝（管理员账号除外）"}, nil
		}
		return TestResult{Valid: false, Message: "用户名或密码不正确，或账号已停用"}, nil
	}
	output, err := s.linux(ctx, hostID, `N='`+name+`'
[ "$(id -u)" = 0 ] || { echo "__FAILED__ root"; exit 1; }
getent passwd "$N" >/dev/null || { echo "__FAILED__ missing"; exit 1; }
printf 'hash|%s\n' "$(getent shadow "$N" | cut -d: -f2)"`)
	if err != nil {
		return TestResult{}, err
	}
	hash := ""
	for _, line := range strings.Split(output, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "hash|"); ok {
			hash = value
		}
	}
	switch {
	case hash == "" || hash == "*" || strings.HasPrefix(hash, "!"):
		return TestResult{Valid: false, Message: "账号没有设置密码或已被锁定"}, nil
	}
	if match, ok := VerifyPassword(password, hash); ok {
		if match {
			return TestResult{Valid: true, Message: "账号和密码正确，可以用它登录远程桌面"}, nil
		}
		return TestResult{Valid: false, Message: "密码不正确"}, nil
	}
	// Other hash schemes (yescrypt, ...): ask PAM's own checker on the host.
	output, err = s.linux(ctx, hostID, `N='`+name+`'
C=$(command -v unix_chkpwd || ls /sbin/unix_chkpwd /usr/sbin/unix_chkpwd 2>/dev/null | head -n 1)
[ -n "$C" ] || { echo "__UNSUPPORTED__"; exit 0; }
if printf '%s' '`+base64.StdEncoding.EncodeToString([]byte(password))+`' | base64 -d | "$C" "$N" nullok >/dev/null 2>&1; then echo __VALID__; else echo __INVALID__; fi`)
	if err != nil {
		return TestResult{}, err
	}
	switch {
	case strings.Contains(output, "__VALID__"):
		return TestResult{Valid: true, Message: "账号和密码正确，可以用它登录远程桌面"}, nil
	case strings.Contains(output, "__INVALID__"):
		return TestResult{Valid: false, Message: "密码不正确"}, nil
	}
	return TestResult{}, errors.New("这台主机的密码格式无法在面板校验，请直接连接试试")
}
