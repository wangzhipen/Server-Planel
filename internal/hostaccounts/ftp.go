package hostaccounts

import (
	"context"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/desktopaccounts"
)

// FTP accounts are local users with no login shell, tagged
// "server-panel-ftp", served by vsftpd. Each one is locked into its folder
// (chroot) and is only let in while listed in the panel's user list; its
// folder and write access live in a per-user vsftpd file. The panel owns a
// marked block of vsftpd.conf and leaves the rest of the file alone.

const (
	ftpTag      = "server-panel-ftp"
	ftpUserList = "/etc/vsftpd.server-panel.userlist"
	ftpUserDir  = "/etc/vsftpd.server-panel.d"
	ftpCert     = "/etc/ssl/private/vsftpd-server-panel.pem"
	// FTPPassiveMin and FTPPassiveMax are the data ports vsftpd uses; they
	// must be open in the host's firewall and any cloud security group.
	FTPPassiveMin = 39000
	FTPPassiveMax = 39100
)

type FTPStatus struct {
	Installed bool `json:"installed"`
	Running   bool `json:"running"`
	// Managed: the panel's settings are in vsftpd.conf.
	Managed  bool         `json:"managed"`
	Config   string       `json:"config"`
	TLS      bool         `json:"tls"`
	ForceTLS bool         `json:"forceTls"`
	Ports    string       `json:"ports"`
	Accounts []FTPAccount `json:"accounts"`
	// ACL: setfacl is available, so folders keep their owner.
	ACL bool `json:"acl"`
	// Other names another FTP server running on the host (pure-ftpd,
	// proftpd). The panel's FTP is vsftpd and leaves that one alone.
	Other string `json:"other,omitempty"`
}

type FTPAccount struct {
	Name      string `json:"name"`
	Directory string `json:"directory"`
	ReadOnly  bool   `json:"readOnly"`
	Enabled   bool   `json:"enabled"`
}

const ftpConfig = `C=/etc/vsftpd.conf; [ -f /etc/vsftpd/vsftpd.conf ] && C=/etc/vsftpd/vsftpd.conf
NL=$(command -v nologin 2>/dev/null || echo /usr/sbin/nologin)
`

// otherFTP sets O to another FTP server the host runs on its own: one whose
// unit is active, or whose process runs outside a container.
const otherFTP = `O=
for u in pure-ftpd pure-ftpd-mysql pure-ftpd-postgresql pure-ftpd-ldap proftpd; do
  [ "$(systemctl is-active "$u" 2>/dev/null)" = active ] && { O=$u; break; }
done
if [ -z "$O" ]; then
  for p in pure-ftpd proftpd; do
    for pid in $(pgrep -x "$p" 2>/dev/null); do
      grep -qE 'docker|containerd|kubepods|libpod|lxc' "/proc/$pid/cgroup" 2>/dev/null && continue
      O=$p; break
    done
    [ -z "$O" ] || break
  done
fi
`

// FTP reports vsftpd and the panel's FTP accounts.
func (s *Service) FTP(ctx context.Context, hostID string) (FTPStatus, error) {
	output, err := s.run(ctx, hostID, ftpConfig+otherFTP+`i=0; command -v vsftpd >/dev/null 2>&1 && i=1
r=0; systemctl is-active --quiet vsftpd 2>/dev/null && r=1
m=0; grep -q '^# server-panel ftp begin' "$C" 2>/dev/null && m=1
t=0; grep -Eq '^[[:space:]]*ssl_enable=YES' "$C" 2>/dev/null && t=1
f=0; grep -Eq '^[[:space:]]*force_local_logins_ssl=YES' "$C" 2>/dev/null && f=1
a=0; command -v setfacl >/dev/null 2>&1 && a=1
echo "ftp|$i|$r|$m|$C|$t|$f|$a|$O"
getent passwd | awk -F: -v t=`+ftpTag+` '$5 == t { print $1 }' | head -n 2000 | while read -r n; do
  d=$(sed -n 's/^local_root=//p' "`+ftpUserDir+`/$n" 2>/dev/null | head -n 1); [ -n "$d" ] || d=$(getent passwd "$n" | cut -d: -f6)
  w=1; grep -q '^write_enable=NO' "`+ftpUserDir+`/$n" 2>/dev/null && w=0
  e=0; grep -qx "$n" `+ftpUserList+` 2>/dev/null && e=1
  echo "account|$n|$d|$w|$e"
done
`, 60*time.Second)
	if err != nil {
		return FTPStatus{}, err
	}
	return parseFTP(output), nil
}

var otherFTPName = regexp.MustCompile(`^(pure-ftpd|pure-ftpd-mysql|pure-ftpd-postgresql|pure-ftpd-ldap|proftpd)$`)

func parseFTP(output string) FTPStatus {
	status := FTPStatus{Accounts: []FTPAccount{}, Ports: "21, 39000-39100"}
	for _, fields := range splitLines(output) {
		switch {
		case fields[0] == "ftp" && len(fields) >= 8:
			status.Installed, status.Running, status.Managed, status.Config = fields[1] == "1", fields[2] == "1", fields[3] == "1", fields[4]
			status.TLS, status.ForceTLS, status.ACL = fields[5] == "1", fields[6] == "1", fields[7] == "1"
			if len(fields) > 8 && otherFTPName.MatchString(fields[8]) {
				status.Other = fields[8]
			}
		case fields[0] == "account" && len(fields) == 5 && namePattern.MatchString(fields[1]):
			status.Accounts = append(status.Accounts, FTPAccount{Name: fields[1], Directory: fields[2], ReadOnly: fields[3] == "0", Enabled: fields[4] == "1"})
		}
	}
	return status
}

// SetupFTP installs vsftpd when missing, writes the panel's settings (no
// anonymous access, every account locked into its folder, passive ports
// 39000-39100, TLS with a self-signed certificate) and starts it. With
// forceTLS, clients must use FTPS (explicit TLS); plain FTP sends the
// password readable on the network.
func (s *Service) SetupFTP(ctx context.Context, hostID string, forceTLS bool) error {
	force := "NO"
	if forceTLS {
		force = "YES"
	}
	_, err := s.run(ctx, hostID, ftpConfig+otherFTP+`[ -z "$O" ] || fail otherftp "$O"
if ! command -v vsftpd >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive apt-get install -y -q vsftpd >/tmp/server-panel-vsftpd.log 2>&1 || { apt-get update -q >/dev/null 2>&1; DEBIAN_FRONTEND=noninteractive apt-get install -y -q vsftpd >/tmp/server-panel-vsftpd.log 2>&1; } || fail install apt-get
  elif command -v dnf >/dev/null 2>&1; then dnf install -y -q vsftpd >/tmp/server-panel-vsftpd.log 2>&1 || fail install dnf
  elif command -v yum >/dev/null 2>&1; then yum install -y -q vsftpd >/tmp/server-panel-vsftpd.log 2>&1 || fail install yum
  else fail install no-package-manager; fi
fi
C=/etc/vsftpd.conf; [ -f /etc/vsftpd/vsftpd.conf ] && C=/etc/vsftpd/vsftpd.conf
[ -f "$C" ] || : > "$C"
[ -f "$C.server-panel.bak" ] || cp -p "$C" "$C.server-panel.bak"
grep -qx "$NL" /etc/shells 2>/dev/null || echo "$NL" >> /etc/shells
mkdir -p `+ftpUserDir+` && chmod 0755 `+ftpUserDir+`
touch `+ftpUserList+` && chmod 0644 `+ftpUserList+`
TLS=YES
if [ ! -s `+ftpCert+` ]; then
  if command -v openssl >/dev/null 2>&1; then
    mkdir -p "$(dirname `+ftpCert+`)"
    openssl req -x509 -nodes -newkey rsa:2048 -days 3650 -subj "/CN=$(hostname)" -keyout `+ftpCert+` -out `+ftpCert+` >/dev/null 2>&1 && chmod 0600 `+ftpCert+` || TLS=NO
  else TLS=NO; fi
fi
FORCE=`+force+`; [ "$TLS" = YES ] || FORCE=NO
T=$(mktemp)
sed '/^# server-panel ftp begin/,/^# server-panel ftp end/d' "$C" | grep -Ev '^[[:space:]]*(anonymous_enable|local_enable|write_enable|local_umask|chroot_local_user|allow_writeable_chroot|userlist_enable|userlist_deny|userlist_file|user_config_dir|pasv_enable|pasv_min_port|pasv_max_port|ssl_enable|rsa_cert_file|rsa_private_key_file|force_local_logins_ssl|force_local_data_ssl|allow_anon_ssl|ssl_tlsv1|ssl_sslv2|ssl_sslv3|require_ssl_reuse|ssl_ciphers|seccomp_sandbox)=' > "$T"
cat >> "$T" <<EOF
# server-panel ftp begin (managed by the panel; changes here are replaced)
anonymous_enable=NO
local_enable=YES
write_enable=YES
local_umask=022
chroot_local_user=YES
allow_writeable_chroot=YES
userlist_enable=YES
userlist_deny=NO
userlist_file=`+ftpUserList+`
user_config_dir=`+ftpUserDir+`
pasv_enable=YES
pasv_min_port=39000
pasv_max_port=39100
seccomp_sandbox=NO
ssl_enable=$TLS
EOF
if [ "$TLS" = YES ]; then cat >> "$T" <<EOF
rsa_cert_file=`+ftpCert+`
rsa_private_key_file=`+ftpCert+`
allow_anon_ssl=NO
force_local_logins_ssl=$FORCE
force_local_data_ssl=$FORCE
ssl_tlsv1_2=YES
ssl_tlsv1_1=NO
ssl_tlsv1=NO
ssl_sslv2=NO
ssl_sslv3=NO
require_ssl_reuse=NO
ssl_ciphers=HIGH
EOF
fi
echo "# server-panel ftp end" >> "$T"
cat "$T" > "$C" && rm -f "$T"
if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q 'Status: active'; then ufw allow 21/tcp >/dev/null; ufw allow 39000:39100/tcp >/dev/null; fi
if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then firewall-cmd --permanent --add-service=ftp >/dev/null; firewall-cmd --permanent --add-port=39000-39100/tcp >/dev/null; firewall-cmd --reload >/dev/null; fi
if command -v systemctl >/dev/null 2>&1; then
  systemctl enable vsftpd >/dev/null 2>&1; systemctl restart vsftpd >/dev/null 2>&1
  sleep 1; systemctl is-active --quiet vsftpd || fail inactive "$(journalctl -u vsftpd -n 3 --no-pager 2>/dev/null | tail -n 1)"
fi
echo __OK__
`, 10*time.Minute)
	return err
}

// FTPInput creates or changes an FTP account. Empty Password keeps it on a
// change.
type FTPInput struct {
	Name      string `json:"name"`
	Password  string `json:"password,omitempty"`
	Directory string `json:"directory"`
	ReadOnly  bool   `json:"readOnly"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

// Folders an FTP account may never be given: the system itself.
var forbiddenRoots = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/proc", "/root", "/run", "/sbin", "/sys", "/usr", "/var/lib", "/var/log", "/var/run", "/var/spool", "/snap"}

func checkDirectory(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !dirPattern.MatchString(value) || strings.Contains(value, "..") {
		return "", invalid("目录需为绝对路径，只含字母、数字和 . _ / @ + -")
	}
	clean := path.Clean(value)
	if clean == "/" {
		return "", invalid("不能把整个系统根目录给 FTP 账号")
	}
	for _, root := range forbiddenRoots {
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return "", invalid("不能把系统目录 %s 给 FTP 账号", root)
		}
	}
	return clean, nil
}

const ownedFTP = `getent passwd "$N" >/dev/null || fail missing $N
[ "$(getent passwd "$N" | cut -d: -f5)" = "` + ftpTag + `" ] || fail notmanaged $N
`

// grant gives $N access to $D: an ACL when setfacl exists (the folder keeps
// its owner, so a website keeps working), otherwise ownership of a folder
// the panel just created.
func grant(readOnly bool) string {
	mode := "rwX"
	if readOnly {
		mode = "rX"
	}
	return `if command -v setfacl >/dev/null 2>&1; then
  setfacl -R -m "u:$N:` + mode + `" "$D" && setfacl -R -d -m "u:$N:` + mode + `" "$D" || echo "__WARN__ acl"
elif [ "$NEW" = 1 ]; then chown "$N" "$D"
else echo "__WARN__ acl"; fi
# vsftpd must be able to reach the folder as the account: let it pass
# through (execute only) the parents it could not enter.
P="$D"; while [ "$P" != / ]; do P=$(dirname "$P"); [ "$P" = / ] && break
  if command -v runuser >/dev/null 2>&1 && ! runuser -u "$N" -- test -x "$P" 2>/dev/null; then setfacl -m "u:$N:--x" "$P" 2>/dev/null || echo "__WARN__ acl"; fi
done
`
}

func revoke() string {
	return `if command -v setfacl >/dev/null 2>&1 && [ -d "$OLD" ]; then setfacl -R -x "u:$N" "$OLD" 2>/dev/null; setfacl -R -d -x "u:$N" "$OLD" 2>/dev/null
  P="$OLD"; while [ "$P" != / ]; do P=$(dirname "$P"); [ "$P" = / ] && break; setfacl -x "u:$N" "$P" 2>/dev/null; done
fi
`
}

func userConfig(readOnly bool) string {
	write := "YES"
	if readOnly {
		write = "NO"
	}
	return `printf 'local_root=%s\nwrite_enable=` + write + `\n' "$D" > ` + ftpUserDir + `/"$N" || fail config
`
}

// CreateFTPAccount adds an FTP account locked into directory (created when
// missing).
func (s *Service) CreateFTPAccount(ctx context.Context, hostID string, input FTPInput) (bool, error) {
	if err := checkName("FTP 用户名", input.Name); err != nil {
		return false, err
	}
	if err := checkPassword(input.Password); err != nil {
		return false, err
	}
	directory, err := checkDirectory(input.Directory)
	if err != nil {
		return false, err
	}
	output, err := s.run(ctx, hostID, ftpConfig+`N=`+quote(input.Name)+`; D=`+quote(directory)+`
grep -q '^# server-panel ftp begin' "$C" 2>/dev/null || fail notsetup
getent passwd "$N" >/dev/null && fail exists $N
getent group "$N" >/dev/null && fail exists $N
NEW=0; [ -d "$D" ] || { mkdir -p "$D" || fail mkdir; NEW=1; }
useradd -M -d "$D" -s "$NL" -c `+ftpTag+` "$N" || fail useradd
usermod -p `+quote(desktopaccounts.HashPassword(input.Password))+` "$N" || { userdel "$N" >/dev/null 2>&1; fail usermod; }
`+userConfig(input.ReadOnly)+grant(input.ReadOnly)+`grep -qx "$N" `+ftpUserList+` || echo "$N" >> `+ftpUserList+`
echo __OK__
`, 5*time.Minute)
	return strings.Contains(output, "__WARN__ acl"), err
}

// UpdateFTPAccount changes the password, folder, write access or whether
// the account may sign in.
func (s *Service) UpdateFTPAccount(ctx context.Context, hostID string, input FTPInput) (bool, error) {
	if err := checkName("FTP 用户名", input.Name); err != nil {
		return false, err
	}
	if input.Password != "" {
		if err := checkPassword(input.Password); err != nil {
			return false, err
		}
	}
	directory, err := checkDirectory(input.Directory)
	if err != nil {
		return false, err
	}
	script := ftpConfig + `N=` + quote(input.Name) + `; D=` + quote(directory) + `
` + ownedFTP + `OLD=$(sed -n 's/^local_root=//p' ` + ftpUserDir + `/"$N" 2>/dev/null | head -n 1); [ -n "$OLD" ] || OLD=$(getent passwd "$N" | cut -d: -f6)
NEW=0; [ -d "$D" ] || { mkdir -p "$D" || fail mkdir; NEW=1; }
` + revoke() + `usermod -d "$D" "$N" || fail usermod
` + userConfig(input.ReadOnly) + grant(input.ReadOnly)
	if input.Password != "" {
		script += `usermod -p ` + quote(desktopaccounts.HashPassword(input.Password)) + ` "$N" || fail usermod
`
	}
	if input.Enabled != nil && !*input.Enabled {
		script += `sed -i "/^$N\$/d" ` + ftpUserList + `
usermod -L "$N" >/dev/null 2>&1
`
	} else if input.Enabled != nil {
		script += `grep -qx "$N" ` + ftpUserList + ` || echo "$N" >> ` + ftpUserList + `
usermod -U "$N" >/dev/null 2>&1
`
	}
	output, err := s.run(ctx, hostID, script+"echo __OK__\n", 5*time.Minute)
	return strings.Contains(output, "__WARN__ acl"), err
}

// DeleteFTPAccount removes the account; its folder and files stay.
func (s *Service) DeleteFTPAccount(ctx context.Context, hostID, name string) error {
	if err := checkName("FTP 用户名", name); err != nil {
		return err
	}
	_, err := s.run(ctx, hostID, ftpConfig+`N=`+quote(name)+`
`+ownedFTP+`OLD=$(sed -n 's/^local_root=//p' `+ftpUserDir+`/"$N" 2>/dev/null | head -n 1)
`+revoke()+`sed -i "/^$N\$/d" `+ftpUserList+` 2>/dev/null
rm -f `+ftpUserDir+`/"$N"
pkill -KILL -u "$N" >/dev/null 2>&1
userdel "$N" || fail userdel
echo __OK__
`, 5*time.Minute)
	return err
}
