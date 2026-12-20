// Package hostsoft looks after the software already on a Linux host, next to
// the software market that installs it:
//   - package updates: what can be upgraded, upgrade one, several or all,
//     and roll a package back to the version it had before (history is kept
//     on the host in /var/lib/server-panel/package-history.tsv);
//   - runtime versions: PHP, Python, Java and Node registered with the
//     alternatives system, and switching the default between them;
//   - configuration files: nginx, php.ini, MySQL/MariaDB, Redis and Docker,
//     edited with a backup, checked with the program's own validator and
//     put back when the check fails.
package hostsoft

import (
	"context"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var (
	ErrInvalid     = errors.New("invalid request")
	ErrUnsupported = errors.New("not supported on this host")
)

// Runner runs a POSIX shell script as root on the host for user.
type Runner func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error)

// Files reads and writes one file on the host for user.
type Files interface {
	Read(ctx context.Context, user hosts.User, hostID, path string) (data []byte, exists bool, err error)
	Write(ctx context.Context, user hosts.User, hostID, path string, data []byte) error
}

type Service struct {
	Run   Runner
	Files Files
	OS    func(user hosts.User, hostID string) (string, error)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

var shellQuote = shellquote.Quote

func clip(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		return "…" + value[len(value)-limit:]
	}
	return value
}

// marker finds a line the script printed starting with name and returns
// the rest of it. Only a line start counts: a host reached through an
// interactive shell echoes the script back, and there the markers sit in
// the middle of "|| { echo ..." lines.
func marker(output, name string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimLeft(line, "\r"); strings.HasPrefix(line, name) {
			return strings.TrimSpace(line[len(name):]), true
		}
	}
	return "", false
}

// run fails on a non-zero exit and turns "__FAILED__ reason" into the error.
func (s *Service) run(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, error) {
	if s == nil || s.Run == nil {
		return "", errors.New("host execution is unavailable")
	}
	output, code, err := s.Run(ctx, user, hostID, script, timeout)
	if err != nil {
		return output, err
	}
	if reason, found := marker(output, "__FAILED__"); found {
		return output, errors.New(reason)
	}
	if reason, found := marker(output, "__UNSUPPORTED__"); found {
		return output, fmt.Errorf("%w: %s", ErrUnsupported, reason)
	}
	if code != 0 {
		return output, fmt.Errorf("exit %d: %s", code, clip(output, 600))
	}
	return output, nil
}

// ---- package updates ----

// Update is one package that can be upgraded.
type Update struct {
	Name      string `json:"name"`
	Current   string `json:"current"`
	Candidate string `json:"candidate"`
	Security  bool   `json:"security"`
}

type Updates struct {
	Manager        string   `json:"manager"` // apt, dnf, yum
	Items          []Update `json:"items"`
	RebootRequired bool     `json:"rebootRequired"`
	Warning        string   `json:"warning,omitempty"`
}

// Change is one recorded version change of a package.
type Change struct {
	At   int64  `json:"at"`
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

const historyFile = "/var/lib/server-panel/package-history.tsv"

// pmDetect sets PM and defines SNAP, which lists every package and version.
const pmDetect = `if command -v apt-get >/dev/null 2>&1; then PM=apt; elif command -v dnf >/dev/null 2>&1; then PM=dnf; elif command -v yum >/dev/null 2>&1; then PM=yum; else echo "__UNSUPPORTED__ only apt, dnf and yum hosts are supported"; exit 0; fi
SNAP() { if [ $PM = apt ]; then dpkg-query -W -f='${Package}\t${Version}\n'; else rpm -qa --qf '%{NAME}.%{ARCH}\t%{VERSION}-%{RELEASE}\n'; fi; }
`

const updatesScript = pmDetect + `T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
printf 'PM %s\n' "$PM"
if [ $PM = apt ]; then
  apt-get update -qq >/dev/null 2>&1 || echo "WARN apt-get update failed; the list may be stale"
  apt-get -s upgrade 2>/dev/null | awk '/^Inst / {if ($3 ~ /^\[/) {c=$3; n=$4} else {c="-"; n=$3}; gsub(/[\[\]]/,"",c); sub(/^\(/,"",n); s=($0 ~ /-security/)?1:0; printf "U %s %s %s %d\n", $2, c, n, s}' | head -n 3000
  [ -f /var/run/reboot-required ] && echo RB
else
  $PM -q check-update >"$T/cu" 2>/dev/null; c=$?
  [ $c = 0 ] || [ $c = 100 ] || echo "WARN $PM check-update failed (exit $c)"
  $PM -q updateinfo list --security 2>/dev/null | awk 'NF>=3 {x=$3; sub(/-[^-]*-[^-]*$/,"",x); print x}' >"$T/sec"
  SNAP >"$T/qa"
  awk 'FILENAME==ARGV[1] {split($0,a,"\t"); v[a[1]]=a[2]; next} FILENAME==ARGV[2] {s[$1]=1; next} NF==3 && $1 ~ /\./ && ($1 in v) {n=$1; sub(/\.[^.]*$/,"",n); sec=(n in s)?1:0; printf "U %s %s %s %d\n", $1, v[$1], $2, sec}' "$T/qa" "$T/sec" "$T/cu" | head -n 3000
  command -v needs-restarting >/dev/null 2>&1 && { needs-restarting -r >/dev/null 2>&1; [ $? -eq 1 ] && echo RB; }
fi
echo __END__
`

func parseUpdates(output string) Updates {
	out := Updates{Items: []Update{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 2 && fields[0] == "PM":
			out.Manager = fields[1]
		case len(fields) >= 4 && fields[0] == "U":
			item := Update{Name: fields[1], Current: fields[2], Candidate: fields[3]}
			item.Security = len(fields) >= 5 && fields[4] == "1"
			out.Items = append(out.Items, item)
		case len(fields) == 1 && fields[0] == "RB":
			out.RebootRequired = true
		case strings.HasPrefix(line, "WARN "):
			out.Warning = strings.TrimPrefix(line, "WARN ")
		}
	}
	sort.SliceStable(out.Items, func(i, j int) bool {
		if out.Items[i].Security != out.Items[j].Security {
			return out.Items[i].Security
		}
		return out.Items[i].Name < out.Items[j].Name
	})
	return out
}

func (s *Service) Updates(ctx context.Context, user hosts.User, hostID string) (Updates, error) {
	if s.isWindows(user, hostID) {
		return s.windowsUpdates(ctx, user, hostID)
	}
	output, err := s.run(ctx, user, hostID, updatesScript, 4*time.Minute)
	if err != nil {
		return Updates{}, err
	}
	if !strings.Contains(output, "__END__") {
		return Updates{}, fmt.Errorf("the update check did not finish: %s", clip(output, 300))
	}
	return parseUpdates(output), nil
}

var (
	packageName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_:~-]{0,200}$`)
	packageVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_:~-]{0,200}$`)
)

// recordChanges wraps an install command: the package list before and
// after, with every difference appended to the history file.
func recordChanges(command string) string {
	return pmDetect + `T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
SNAP >"$T/before"
export DEBIAN_FRONTEND=noninteractive
{ ` + command + ` ; } >"$T/log" 2>&1; R=$?
tail -n 60 "$T/log"
SNAP >"$T/after"
mkdir -p /var/lib/server-panel
awk -F '\t' -v at="$(date +%s)" 'NR==FNR {a[$1]=$2; h[$1,$2]=1; next} ($1 in a) && !(($1,$2) in h) && $1 !~ /^gpg-pubkey/ {h[$1,$2]=1; print at"\t"$1"\t"a[$1]"\t"$2}' "$T/before" "$T/after" | tee -a ` + historyFile + ` | sed 's/^/CHANGED /'
[ $R = 0 ] || echo "__FAILED__ the package manager exited with $R"
`
}

// Upgrade upgrades the named packages, or everything when names is empty.
func (s *Service) Upgrade(ctx context.Context, user hosts.User, hostID string, names []string) (string, error) {
	if s.isWindows(user, hostID) {
		return s.windowsUpgrade(ctx, user, hostID, names)
	}
	quoted := make([]string, 0, len(names))
	for _, name := range names {
		if !packageName.MatchString(name) {
			return "", invalid("软件包名 %q 不合法", name)
		}
		quoted = append(quoted, shellQuote(name))
	}
	if len(quoted) > 500 {
		return "", invalid("一次最多升级 500 个软件包")
	}
	list := strings.Join(quoted, " ")
	command := `if [ $PM = apt ]; then apt-get -y -o Dpkg::Options::=--force-confold install --only-upgrade ` + list + `; else $PM -y upgrade ` + list + `; fi`
	if len(quoted) == 0 {
		command = `if [ $PM = apt ]; then apt-get -y -o Dpkg::Options::=--force-confold upgrade; else $PM -y upgrade; fi`
	}
	return s.run(ctx, user, hostID, recordChanges(command), 10*time.Minute)
}

// Rollback installs version of name again, from the repositories or apt's
// package cache; it fails when neither still has it.
func (s *Service) Rollback(ctx context.Context, user hosts.User, hostID, name, version string) (string, error) {
	if !packageName.MatchString(name) || !packageVersion.MatchString(version) {
		return "", invalid("软件包名或版本不合法")
	}
	// rpm names carry the architecture: name.arch -> name-version.arch.
	spec := name + "-" + version
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		spec = name[:dot] + "-" + version + name[dot:]
	}
	command := `if [ $PM = apt ]; then apt-get -y --allow-downgrades -o Dpkg::Options::=--force-confold install ` + shellQuote(name+"="+version) + `; else $PM -y downgrade ` + shellQuote(spec) + ` || $PM -y install ` + shellQuote(spec) + `; fi`
	output, err := s.run(ctx, user, hostID, recordChanges(command), 10*time.Minute)
	if err != nil && (strings.Contains(output, "not found") || strings.Contains(output, "No package") || strings.Contains(output, "No match")) {
		return output, fmt.Errorf("仓库和本机缓存里都没有 %s %s 了，无法回滚：%w", name, version, err)
	}
	return output, err
}

func (s *Service) History(ctx context.Context, user hosts.User, hostID string) ([]Change, error) {
	output, err := s.run(ctx, user, hostID, `[ -f `+historyFile+` ] && tail -n 500 `+historyFile+`; echo __END__`, 30*time.Second)
	if err != nil {
		return nil, err
	}
	return parseHistory(output), nil
}

func parseHistory(output string) []Change {
	out := []Change{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 4 {
			continue
		}
		at, err := strconv.ParseInt(fields[0], 10, 64)
		// Imported signing keys are no packages to roll back.
		if err != nil || strings.HasPrefix(fields[1], "gpg-pubkey") {
			continue
		}
		out = append(out, Change{At: at, Name: fields[1], From: fields[2], To: fields[3]})
	}
	// Newest first.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
