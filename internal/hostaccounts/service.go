// Package hostaccounts manages the accounts of a Linux host: its system
// users and groups, who may use sudo, and FTP accounts served by vsftpd.
// Every change runs as root over the host execution channel (Agent root
// broker or the SSH account with passwordless sudo); passwords leave the
// panel only as SHA-512 crypt hashes. Accounts below UID 1000 and root are
// shown but never changed, and the account the panel itself signs in with
// is never locked, deleted or stripped of sudo.
package hostaccounts

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalid     = errors.New("invalid host account request")
	ErrUnavailable = errors.New("host accounts are unavailable on this host")
)

type userError struct{ msg string }

func (e *userError) Error() string        { return e.msg }
func (e *userError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error { return &userError{fmt.Sprintf(format, args...)} }

// Runner runs a POSIX shell script on a managed host.
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)

// Service drives one host at a time; Platform reports its OS so Windows
// hosts are refused before any Linux script is sent.
type Service struct {
	Runner   Runner
	Platform func(ctx context.Context, hostID string) (string, error)
}

var (
	namePattern    = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	commentPattern = regexp.MustCompile(`^[\p{L}\p{N} ._@,()-]{0,64}$`)
	dirPattern     = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]{0,250}$`)
)

func (s *Service) linux(ctx context.Context, hostID string) error {
	if s == nil || s.Runner == nil || s.Platform == nil {
		return ErrUnavailable
	}
	platform, err := s.Platform(ctx, hostID)
	if err != nil {
		return err
	}
	value := strings.ToLower(strings.TrimSpace(platform))
	if strings.Contains(value, "windows") {
		return invalid("Windows 主机的账号请在「远程桌面账号」里管理")
	}
	return nil
}

// asRoot runs the script as root, through sudo -n when the channel signs in
// as another account. SUDO_USER then names that account.
func asRoot(script string) string {
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(prelude+script)) + `' | base64 -d | $S sh`
}

// prelude: fail prints one machine-readable reason and stops.
const prelude = `fail() { echo "__FAILED__ $*"; exit 1; }
[ "$(id -u)" = 0 ] || fail root
`

func (s *Service) run(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
	if err := s.linux(ctx, hostID); err != nil {
		return "", err
	}
	output, _, err := s.Runner(ctx, hostID, asRoot(script), timeout)
	if index := strings.Index(output, "__FAILED__"); index >= 0 {
		return output, failure(strings.TrimSpace(strings.SplitN(output[index+len("__FAILED__"):], "\n", 2)[0]))
	}
	if err != nil {
		return output, err
	}
	return output, nil
}

func failure(reason string) error {
	word, rest, _ := strings.Cut(reason, " ")
	switch word {
	case "root":
		return errors.New("需要 root 权限：Agent 未以 root 运行，或 SSH 账号不能免密 sudo")
	case "exists":
		return invalid("%s 已存在", rest)
	case "missing":
		return invalid("%s 不存在", rest)
	case "system":
		return invalid("%s 是系统账号或系统组（UID/GID 小于 1000），面板不会修改它", rest)
	case "self":
		return invalid("%s 是面板登录这台主机所用的账号，不能锁定、删除或取消它的 sudo", rest)
	case "nogroup":
		return invalid("用户组 %s 不存在", rest)
	case "noshell":
		return invalid("这台主机上没有 %s", rest)
	case "primary":
		return invalid("用户组 %s 还是 %s 的主组，请先删除或修改这些用户", strings.SplitN(rest, " ", 2)[0], strings.Join(strings.Fields(rest)[1:], "、"))
	case "nosudo":
		return invalid("这台主机没有安装 sudo")
	case "nosudoersd":
		return invalid("/etc/sudoers 没有包含 /etc/sudoers.d，面板无法单独管理 sudo 规则")
	case "sudoers":
		return invalid("生成的 sudo 规则没有通过 visudo 检查，已放弃修改")
	case "notmanaged":
		return invalid("%s 不是面板创建的 FTP 账号，面板不会修改它", rest)
	case "notsetup":
		return invalid("请先开启 FTP 服务")
	case "otherftp":
		return invalid("这台主机已经在运行 %s，它占用 FTP 的 21 端口。面板的 FTP 基于 vsftpd，不会再装一个和它抢端口；请继续用 %s 管理现有 FTP 账号，或先停用它", rest, rest)
	case "install":
		return fmt.Errorf("安装 vsftpd 失败：%s", rest)
	case "inactive":
		return fmt.Errorf("vsftpd 没有启动起来：%s", rest)
	}
	return fmt.Errorf("主机操作失败：%s", reason)
}

func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

func checkName(kind, name string) error {
	if !namePattern.MatchString(name) {
		return invalid("%s需以小写字母或 _ 开头，只含小写字母、数字、_ 和 -，最长 32 位", kind)
	}
	if name == "root" {
		return invalid("面板不会修改 root")
	}
	return nil
}

func checkPassword(password string) error {
	if len(password) < 8 || len(password) > 128 {
		return invalid("密码需为 8–128 个字符")
	}
	if strings.ContainsAny(password, "\r\n\x00") {
		return invalid("密码不能包含换行")
	}
	return nil
}

func splitLines(output string) [][]string {
	rows := [][]string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			rows = append(rows, strings.Split(line, "|"))
		}
	}
	return rows
}

func splitList(value string, sep string) []string {
	out := []string{}
	for _, item := range strings.Split(value, sep) {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
