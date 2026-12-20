package hostaccounts

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/desktopaccounts"
)

// Sudo modes. "group" means membership of the sudo (Debian, Ubuntu) or
// wheel (RHEL family) group, set outside the panel; the panel's own rule is
// a file in /etc/sudoers.d.
const (
	SudoNone     = "none"
	SudoPassword = "password"
	SudoNoPasswd = "nopasswd"
	SudoGroup    = "group"
	SudoRoot     = "root"
)

// shells the panel offers; each must also exist on the host.
var shells = map[string]bool{"/bin/bash": true, "/bin/sh": true, "/bin/zsh": true, "/usr/bin/zsh": true, "/usr/bin/fish": true, "/usr/sbin/nologin": true, "/sbin/nologin": true, "/bin/false": true}

type User struct {
	Name    string   `json:"name"`
	UID     int      `json:"uid"`
	GID     int      `json:"gid"`
	Group   string   `json:"group"`
	Home    string   `json:"home"`
	Shell   string   `json:"shell"`
	Comment string   `json:"comment"`
	Groups  []string `json:"groups"`
	Locked  bool     `json:"locked"`
	Sudo    string   `json:"sudo"`
	System  bool     `json:"system"`
	// Self is the account the panel signs in to this host with.
	Self bool `json:"self,omitempty"`
}

type Group struct {
	Name    string   `json:"name"`
	GID     int      `json:"gid"`
	Members []string `json:"members"`
	System  bool     `json:"system"`
}

type Accounts struct {
	Users     []User   `json:"users"`
	Groups    []Group  `json:"groups"`
	SudoGroup string   `json:"sudoGroup"`
	Shells    []string `json:"shells"`
	// SudoReady: sudo is installed and reads /etc/sudoers.d.
	SudoReady bool `json:"sudoReady"`
}

const sudoSetup = `SG=sudo; getent group sudo >/dev/null 2>&1 || SG=wheel
SR=0; command -v sudo >/dev/null 2>&1 && grep -Eqs '^[@#]includedir[[:space:]]+/etc/sudoers.d' /etc/sudoers && SR=1
`

func system(id int) bool { return id < 1000 || id >= 60000 }

// List reads every user and group (at most 3000 of each).
func (s *Service) List(ctx context.Context, hostID string) (Accounts, error) {
	if win, err := s.isWindows(ctx, hostID); err != nil {
		return Accounts{}, err
	} else if win {
		return s.listWindows(ctx, hostID)
	}
	output, err := s.run(ctx, hostID, sudoSetup+`echo "sudogroup|$SG|$SR|${SUDO_USER:-}"
for sh in /bin/bash /bin/sh /bin/zsh /usr/bin/zsh /usr/bin/fish /usr/sbin/nologin /sbin/nologin /bin/false; do [ -x "$sh" ] && echo "shell|$sh"; done
getent group | head -n 3000 | while IFS=: read -r n x g m; do echo "group|$n|$g|$m"; done
getent passwd | head -n 3000 | while IFS=: read -r n x u g c h sh; do
  p=$(getent shadow "$n" 2>/dev/null | cut -d: -f2); l=0; case "$p" in '!'*) l=1 ;; esac
  e=$(getent shadow "$n" 2>/dev/null | cut -d: -f8); [ -n "$e" ] && [ "$e" -le 1 ] 2>/dev/null && l=1
  f=/etc/sudoers.d/90-server-panel-$n; su=none
  if [ "$u" = 0 ]; then su=root; elif [ -f "$f" ]; then if grep -q NOPASSWD "$f"; then su=nopasswd; else su=password; fi
  elif id -nG "$n" 2>/dev/null | tr ' ' '\n' | grep -qx "$SG"; then su=group; fi
  c=$(printf '%s' "$c" | tr -d '|\r\n')
  echo "user|$n|$u|$g|$h|$sh|$c|$l|$(id -nG "$n" 2>/dev/null | tr ' ' ',')|$su"
done
`, 60*time.Second)
	if err != nil {
		return Accounts{}, err
	}
	return parseAccounts(output), nil
}

func parseAccounts(output string) Accounts {
	accounts := Accounts{Users: []User{}, Groups: []Group{}, Shells: []string{}, SudoGroup: "sudo"}
	self := ""
	groupNames := map[int]string{}
	for _, fields := range splitLines(output) {
		switch {
		case fields[0] == "sudogroup" && len(fields) == 4:
			accounts.SudoGroup, accounts.SudoReady, self = fields[1], fields[2] == "1", fields[3]
		case fields[0] == "shell" && len(fields) == 2 && shells[fields[1]]:
			accounts.Shells = append(accounts.Shells, fields[1])
		case fields[0] == "group" && len(fields) == 4:
			gid, err := strconv.Atoi(fields[2])
			if err != nil {
				continue
			}
			groupNames[gid] = fields[1]
			accounts.Groups = append(accounts.Groups, Group{Name: fields[1], GID: gid, Members: splitList(fields[3], ","), System: system(gid)})
		case fields[0] == "user" && len(fields) == 10:
			uid, err1 := strconv.Atoi(fields[2])
			gid, err2 := strconv.Atoi(fields[3])
			if err1 != nil || err2 != nil {
				continue
			}
			groups := splitList(fields[8], ",")
			accounts.Users = append(accounts.Users, User{Name: fields[1], UID: uid, GID: gid, Home: fields[4], Shell: fields[5], Comment: fields[6], Locked: fields[7] == "1", Groups: groups, Sudo: fields[9], System: system(uid), Self: self != "" && fields[1] == self})
		}
	}
	for index := range accounts.Users {
		accounts.Users[index].Group = groupNames[accounts.Users[index].GID]
	}
	sort.SliceStable(accounts.Users, func(i, j int) bool {
		if accounts.Users[i].System != accounts.Users[j].System {
			return !accounts.Users[i].System
		}
		return accounts.Users[i].UID < accounts.Users[j].UID
	})
	sort.SliceStable(accounts.Groups, func(i, j int) bool {
		if accounts.Groups[i].System != accounts.Groups[j].System {
			return !accounts.Groups[i].System
		}
		return accounts.Groups[i].GID < accounts.Groups[j].GID
	})
	return accounts
}

// UserInput creates or changes a user. Groups is the full list of
// supplementary groups; Sudo is none, password or nopasswd.
type UserInput struct {
	Name     string   `json:"name"`
	Password string   `json:"password,omitempty"`
	Shell    string   `json:"shell"`
	Comment  string   `json:"comment"`
	Groups   []string `json:"groups"`
	Sudo     string   `json:"sudo"`
	Locked   bool     `json:"locked"`
}

func (s *Service) checkUser(input *UserInput, create bool) error {
	input.Name = strings.TrimSpace(input.Name)
	if err := checkName("用户名", input.Name); err != nil {
		return err
	}
	if input.Shell == "" {
		input.Shell = "/bin/bash"
	}
	if !shells[input.Shell] {
		return invalid("不支持的登录 Shell %s", input.Shell)
	}
	input.Comment = strings.TrimSpace(input.Comment)
	if !commentPattern.MatchString(input.Comment) {
		return invalid("备注最长 64 个字符，只能包含文字、数字、空格和 . _ @ , ( ) -")
	}
	if create || input.Password != "" {
		if err := checkPassword(input.Password); err != nil {
			return err
		}
	}
	switch input.Sudo {
	case "":
		input.Sudo = SudoNone
	case SudoNone, SudoPassword, SudoNoPasswd:
	case SudoGroup:
		// Kept as is: membership of the sudo group stays in Groups.
	default:
		return invalid("sudo 权限只能是 none、password 或 nopasswd")
	}
	seen := map[string]bool{}
	groups := []string{}
	for _, group := range input.Groups {
		group = strings.TrimSpace(group)
		if group == "" || seen[group] {
			continue
		}
		if !namePattern.MatchString(group) {
			return invalid("用户组名 %s 不合法", group)
		}
		seen[group] = true
		groups = append(groups, group)
	}
	if len(groups) > 64 {
		return invalid("附加用户组最多 64 个")
	}
	input.Groups = groups
	return nil
}

// sudoScript sets the panel's sudoers rule for $N (and drops sudo group
// membership when sudo is turned off).
func sudoScript(mode string) string {
	if mode == SudoGroup {
		return ""
	}
	script := `F=/etc/sudoers.d/90-server-panel-$N
`
	switch mode {
	case SudoNone:
		script += `rm -f "$F"
if id -nG "$N" | tr ' ' '\n' | grep -qx "$SG"; then gpasswd -d "$N" "$SG" >/dev/null 2>&1 || fail sudogroup; fi
`
	default:
		rule := `$N ALL=(ALL:ALL) ALL`
		if mode == SudoNoPasswd {
			rule = `$N ALL=(ALL:ALL) NOPASSWD: ALL`
		}
		script += `[ "$SR" = 1 ] || { command -v sudo >/dev/null 2>&1 || fail nosudo; fail nosudoersd; }
T=/etc/sudoers.d/.server-panel-$N.tmp
printf '# managed by server-panel\n%s\n' "` + rule + `" > "$T" && chmod 0440 "$T" || fail sudoers
if command -v visudo >/dev/null 2>&1; then visudo -cf "$T" >/dev/null 2>&1 || { rm -f "$T"; fail sudoers; }; fi
mv -f "$T" "$F" || fail sudoers
`
	}
	return script
}

func groupsScript(groups []string) string {
	script := ""
	for _, group := range groups {
		script += `getent group ` + quote(group) + ` >/dev/null || fail nogroup ` + group + "\n"
	}
	return script
}

// withoutSudoGroup drops the sudo/wheel group from the list unless the
// person keeps membership-based sudo.
func withoutSudoGroup(groups []string, mode string) []string {
	if mode == SudoGroup {
		return groups
	}
	out := []string{}
	for _, group := range groups {
		if group != "sudo" && group != "wheel" {
			out = append(out, group)
		}
	}
	return out
}

// CreateUser adds a user with a home folder.
func (s *Service) CreateUser(ctx context.Context, hostID string, input UserInput) error {
	if win, err := s.isWindows(ctx, hostID); err != nil {
		return err
	} else if win {
		return s.createWindowsUser(ctx, hostID, input)
	}
	if err := s.checkUser(&input, true); err != nil {
		return err
	}
	if input.Sudo == SudoGroup {
		input.Sudo = SudoNone
	}
	groups := withoutSudoGroup(input.Groups, input.Sudo)
	flags := ""
	if len(groups) > 0 {
		flags = " -G " + quote(strings.Join(groups, ","))
	}
	_, err := s.run(ctx, hostID, sudoSetup+`N=`+quote(input.Name)+`
getent passwd "$N" >/dev/null && fail exists $N
getent group "$N" >/dev/null && fail exists $N
[ -x `+quote(input.Shell)+` ] || fail noshell `+input.Shell+`
`+groupsScript(groups)+`useradd -m -s `+quote(input.Shell)+` -c `+quote(input.Comment)+flags+` "$N" || fail useradd
usermod -p `+quote(desktopaccounts.HashPassword(input.Password))+` "$N" || { userdel -r "$N" >/dev/null 2>&1; fail usermod; }
`+sudoScript(input.Sudo)+`echo __OK__
`, 90*time.Second)
	return err
}

const ownedUser = `getent passwd "$N" >/dev/null || fail missing $N
U=$(id -u "$N"); [ "$U" -ge 1000 ] && [ "$U" -lt 60000 ] || fail system $N
`

const notSelf = `[ "$N" = "${SUDO_USER:-}" ] && fail self $N
`

// UpdateUser changes a user's shell, note, groups, lock and sudo rule.
func (s *Service) UpdateUser(ctx context.Context, hostID string, input UserInput) error {
	if win, err := s.isWindows(ctx, hostID); err != nil {
		return err
	} else if win {
		return s.updateWindowsUser(ctx, hostID, input)
	}
	if err := s.checkUser(&input, false); err != nil {
		return err
	}
	groups := withoutSudoGroup(input.Groups, input.Sudo)
	script := sudoSetup + `N=` + quote(input.Name) + `
` + ownedUser + `[ -x ` + quote(input.Shell) + ` ] || fail noshell ` + input.Shell + `
` + groupsScript(groups)
	// Never cut off the account the panel signs in with.
	if input.Locked {
		script += notSelf
	}
	if input.Sudo == SudoNone {
		script += `if [ "$N" = "${SUDO_USER:-}" ]; then fail self $N; fi
`
	}
	script += `usermod -s ` + quote(input.Shell) + ` -c ` + quote(input.Comment) + ` -G ` + quote(strings.Join(groups, ",")) + ` "$N" || fail usermod
`
	if input.Password != "" {
		script += `usermod -p ` + quote(desktopaccounts.HashPassword(input.Password)) + ` "$N" || fail usermod
`
	}
	if input.Locked {
		script += `usermod -L -e 1 "$N" || fail usermod
`
	} else {
		script += `case "$(getent shadow "$N" | cut -d: -f2)" in '!'*) usermod -U "$N" >/dev/null 2>&1 || true ;; esac
chage -E -1 "$N" >/dev/null 2>&1 || usermod -e '' "$N" >/dev/null 2>&1 || true
`
	}
	script += sudoScript(input.Sudo) + "echo __OK__\n"
	_, err := s.run(ctx, hostID, script, 90*time.Second)
	return err
}

// SetPassword changes a user's password.
func (s *Service) SetPassword(ctx context.Context, hostID, name, password string) error {
	if win, err := s.isWindows(ctx, hostID); err != nil {
		return err
	} else if win {
		return s.setWindowsPassword(ctx, hostID, name, password)
	}
	if err := checkName("用户名", name); err != nil {
		return err
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	_, err := s.run(ctx, hostID, `N=`+quote(name)+`
`+ownedUser+`usermod -p `+quote(desktopaccounts.HashPassword(password))+` "$N" || fail usermod
echo __OK__
`, 60*time.Second)
	return err
}

// DeleteUser removes a user, its sudo rule and, when asked, its home folder.
func (s *Service) DeleteUser(ctx context.Context, hostID, name string, removeHome bool) error {
	if win, err := s.isWindows(ctx, hostID); err != nil {
		return err
	} else if win {
		return s.deleteWindowsUser(ctx, hostID, name)
	}
	if err := checkName("用户名", name); err != nil {
		return err
	}
	flag := ""
	if removeHome {
		flag = " -r"
	}
	_, err := s.run(ctx, hostID, `N=`+quote(name)+`
`+ownedUser+notSelf+`pkill -KILL -u "$N" >/dev/null 2>&1; sleep 1
userdel`+flag+` "$N" >/dev/null 2>&1 || userdel "$N" || fail userdel
rm -f /etc/sudoers.d/90-server-panel-$N
echo __OK__
`, 90*time.Second)
	return err
}

// CreateGroup adds a group.
func (s *Service) CreateGroup(ctx context.Context, hostID, name string) error {
	if win, err := s.isWindows(ctx, hostID); err != nil {
		return err
	} else if win {
		return s.createWindowsGroup(ctx, hostID, name)
	}
	if err := checkName("用户组名", name); err != nil {
		return err
	}
	_, err := s.run(ctx, hostID, `N=`+quote(name)+`
getent group "$N" >/dev/null && fail exists $N
groupadd "$N" || fail groupadd
echo __OK__
`, 60*time.Second)
	return err
}

// DeleteGroup removes a group that no user has as its primary group.
func (s *Service) DeleteGroup(ctx context.Context, hostID, name string) error {
	if win, err := s.isWindows(ctx, hostID); err != nil {
		return err
	} else if win {
		return s.deleteWindowsGroup(ctx, hostID, name)
	}
	if err := checkName("用户组名", name); err != nil {
		return err
	}
	if name == "sudo" || name == "wheel" {
		return invalid("面板不会删除 %s 组", name)
	}
	_, err := s.run(ctx, hostID, `N=`+quote(name)+`
getent group "$N" >/dev/null || fail missing $N
G=$(getent group "$N" | cut -d: -f3); [ "$G" -ge 1000 ] && [ "$G" -lt 60000 ] || fail system $N
P=$(getent passwd | awk -F: -v g="$G" '$4 == g { printf "%s ", $1 }')
[ -z "$P" ] || fail primary $N $P
groupdel "$N" || fail groupdel
echo __OK__
`, 60*time.Second)
	return err
}
