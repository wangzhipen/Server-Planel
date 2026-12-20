package hostaccounts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	winNamePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,19}$`)
	winGroupPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)
	winSystemUsers  = map[string]bool{
		"administrator":      true,
		"guest":              true,
		"defaultaccount":     true,
		"wdagutilityaccount": true,
	}
	winBuiltinGroups = map[string]bool{
		"administrators":                  true,
		"users":                           true,
		"guests":                          true,
		"remote desktop users":            true,
		"remote management users":         true,
		"backup operators":                true,
		"power users":                     true,
		"iis_iusrs":                       true,
		"hyper-v administrators":          true,
		"event log readers":               true,
		"performance log users":           true,
		"performance monitor users":       true,
		"distributed com users":           true,
		"network configuration operators": true,
		"cryptographic operators":         true,
		"device owners":                   true,
		"system managed accounts group":   true,
	}
)

func psQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func (s *Service) isWindows(ctx context.Context, hostID string) (bool, error) {
	if s == nil || s.Runner == nil || s.Platform == nil {
		return false, ErrUnavailable
	}
	platform, err := s.Platform(ctx, hostID)
	if err != nil {
		return false, err
	}
	return strings.Contains(strings.ToLower(strings.TrimSpace(platform)), "windows"), nil
}

func (s *Service) runPS(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
	output, code, err := s.Runner(ctx, hostID, script, timeout)
	if index := strings.Index(output, "__FAILED__"); index >= 0 {
		reason := strings.TrimSpace(strings.SplitN(output[index+len("__FAILED__"):], "\n", 2)[0])
		return output, invalid("%s", reason)
	}
	if err != nil {
		return output, err
	}
	if code != 0 && !strings.Contains(output, "__OK__") && !strings.Contains(output, "__WIN_ACCOUNTS_JSON__") {
		return output, fmt.Errorf("windows account command failed (exit %d): %s", code, strings.TrimSpace(output))
	}
	return output, nil
}

const winListAccountsScript = `$ErrorActionPreference = 'SilentlyContinue'
$users = @(Get-LocalUser | ForEach-Object {
  [pscustomobject]@{
    name = [string]$_.Name
    description = [string]$_.Description
    enabled = [bool]$_.Enabled
    sid = [string]$_.SID
  }
})
$groups = @(Get-LocalGroup | ForEach-Object {
  $gname = [string]$_.Name
  $members = @(Get-LocalGroupMember -Group $gname -ErrorAction SilentlyContinue | ForEach-Object {
    $m = [string]$_.Name
    if ($m -match '\\([^\\]+)$') { $Matches[1] } else { $m }
  })
  [pscustomobject]@{
    name = $gname
    members = $members
  }
})
$payload = [pscustomobject]@{ users = $users; groups = $groups }
Write-Output '__WIN_ACCOUNTS_JSON__'
$payload | ConvertTo-Json -Depth 4 -Compress
`

type winAccountsPayload struct {
	Users []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Enabled     bool   `json:"enabled"`
		SID         string `json:"sid"`
	} `json:"users"`
	Groups []struct {
		Name    string   `json:"name"`
		Members []string `json:"members"`
	} `json:"groups"`
}

func (s *Service) listWindows(ctx context.Context, hostID string) (Accounts, error) {
	output, err := s.runPS(ctx, hostID, winListAccountsScript, 60*time.Second)
	if err != nil {
		return Accounts{}, err
	}
	return parseWindowsAccounts(output)
}

func parseWindowsAccounts(output string) (Accounts, error) {
	_, rest, found := strings.Cut(output, "__WIN_ACCOUNTS_JSON__")
	if !found {
		return Accounts{}, fmt.Errorf("unexpected windows accounts output")
	}
	raw := strings.TrimSpace(rest)
	start := strings.IndexByte(raw, '{')
	end := strings.LastIndexByte(raw, '}')
	if start < 0 || end <= start {
		return Accounts{}, fmt.Errorf("windows accounts json missing")
	}
	var payload winAccountsPayload
	if err := json.Unmarshal([]byte(raw[start:end+1]), &payload); err != nil {
		return Accounts{}, fmt.Errorf("parse windows accounts: %w", err)
	}
	userGroups := map[string][]string{}
	groups := make([]Group, 0, len(payload.Groups))
	for i, g := range payload.Groups {
		name := strings.TrimSpace(g.Name)
		if name == "" {
			continue
		}
		members := g.Members
		if members == nil {
			members = []string{}
		}
		for _, m := range members {
			member := strings.TrimSpace(m)
			if idx := strings.LastIndex(member, `\`); idx >= 0 {
				member = member[idx+1:]
			}
			key := strings.ToLower(member)
			userGroups[key] = append(userGroups[key], name)
		}
		groups = append(groups, Group{
			Name:    name,
			GID:     1000 + i,
			Members: members,
			System:  winBuiltinGroups[strings.ToLower(name)],
		})
	}
	users := make([]User, 0, len(payload.Users))
	for i, u := range payload.Users {
		name := strings.TrimSpace(u.Name)
		if name == "" {
			continue
		}
		lower := strings.ToLower(name)
		gList := userGroups[lower]
		if gList == nil {
			gList = []string{}
		}
		sudo := SudoNone
		if lower == "administrator" {
			sudo = SudoRoot
		} else {
			for _, gn := range gList {
				if strings.EqualFold(gn, "Administrators") {
					sudo = SudoGroup
					break
				}
			}
		}
		users = append(users, User{
			Name:    name,
			UID:     1000 + i,
			GID:     1000,
			Group:   "Users",
			Home:    `C:\Users\` + name,
			Shell:   "powershell.exe",
			Comment: strings.TrimSpace(u.Description),
			Groups:  gList,
			Locked:  !u.Enabled,
			Sudo:    sudo,
			System:  winSystemUsers[lower],
		})
	}
	return Accounts{
		Users:     users,
		Groups:    groups,
		SudoGroup: "Administrators",
		Shells:    []string{"powershell.exe"},
		SudoReady: true,
	}, nil
}

func checkWindowsUserInput(input *UserInput, create bool) error {
	input.Name = strings.TrimSpace(input.Name)
	if !winNamePattern.MatchString(input.Name) {
		return invalid("Windows 用户名须为 1-20 位字母、数字或 . _ -")
	}
	if winSystemUsers[strings.ToLower(input.Name)] {
		return invalid("%s 是 Windows 内置系统账号，面板不会修改它", input.Name)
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
	seen := map[string]bool{}
	clean := []string{}
	for _, g := range input.Groups {
		g = strings.TrimSpace(g)
		if g == "" || seen[strings.ToLower(g)] {
			continue
		}
		if !winGroupPattern.MatchString(g) {
			return invalid("Windows 用户组名 %s 不合法", g)
		}
		seen[strings.ToLower(g)] = true
		clean = append(clean, g)
	}
	input.Groups = clean
	return nil
}

func psSecurePassword(password string) string {
	b64 := base64.StdEncoding.EncodeToString([]byte(password))
	return "$pw = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + b64 + "')); $sec = ConvertTo-SecureString -String $pw -AsPlainText -Force"
}

func (s *Service) createWindowsUser(ctx context.Context, hostID string, input UserInput) error {
	if err := checkWindowsUserInput(&input, true); err != nil {
		return err
	}
	var sb strings.Builder
	sb.WriteString("$ErrorActionPreference = 'Stop'\n")
	sb.WriteString("$n = " + psQuote(input.Name) + "\n")
	sb.WriteString("if (Get-LocalUser -Name $n -ErrorAction SilentlyContinue) { Write-Output ('__FAILED__ ' + $n + ' 已存在'); exit 1 }\n")
	sb.WriteString(psSecurePassword(input.Password) + "\n")
	sb.WriteString("New-LocalUser -Name $n -Password $sec -Description " + psQuote(input.Comment) + " -PasswordNeverExpires:$false | Out-Null\n")
	sb.WriteString("Add-LocalGroupMember -Group 'Users' -Member $n -ErrorAction SilentlyContinue\n")
	if input.Sudo != "" && input.Sudo != SudoNone {
		sb.WriteString("Add-LocalGroupMember -Group 'Administrators' -Member $n -ErrorAction SilentlyContinue\n")
	}
	for _, g := range input.Groups {
		sb.WriteString("Add-LocalGroupMember -Group " + psQuote(g) + " -Member $n -ErrorAction SilentlyContinue\n")
	}
	if input.Locked {
		sb.WriteString("Disable-LocalUser -Name $n\n")
	}
	sb.WriteString("Write-Output '__OK__'\n")
	_, err := s.runPS(ctx, hostID, sb.String(), 60*time.Second)
	return err
}

func (s *Service) updateWindowsUser(ctx context.Context, hostID string, input UserInput) error {
	if err := checkWindowsUserInput(&input, false); err != nil {
		return err
	}
	var sb strings.Builder
	sb.WriteString("$ErrorActionPreference = 'Stop'\n")
	sb.WriteString("$n = " + psQuote(input.Name) + "\n")
	sb.WriteString("if (-not (Get-LocalUser -Name $n -ErrorAction SilentlyContinue)) { Write-Output ('__FAILED__ ' + $n + ' 不存在'); exit 1 }\n")
	sb.WriteString("Set-LocalUser -Name $n -Description " + psQuote(input.Comment) + "\n")
	if input.Password != "" {
		sb.WriteString(psSecurePassword(input.Password) + "\n")
		sb.WriteString("Set-LocalUser -Name $n -Password $sec\n")
	}
	if input.Locked {
		sb.WriteString("Disable-LocalUser -Name $n\n")
	} else {
		sb.WriteString("Enable-LocalUser -Name $n\n")
	}
	if input.Sudo != "" && input.Sudo != SudoNone {
		sb.WriteString("Add-LocalGroupMember -Group 'Administrators' -Member $n -ErrorAction SilentlyContinue\n")
	} else {
		sb.WriteString("Remove-LocalGroupMember -Group 'Administrators' -Member $n -ErrorAction SilentlyContinue\n")
	}
	for _, g := range input.Groups {
		if strings.EqualFold(g, "Administrators") || strings.EqualFold(g, "Users") {
			continue
		}
		sb.WriteString("Add-LocalGroupMember -Group " + psQuote(g) + " -Member $n -ErrorAction SilentlyContinue\n")
	}
	sb.WriteString("Write-Output '__OK__'\n")
	_, err := s.runPS(ctx, hostID, sb.String(), 60*time.Second)
	return err
}

func (s *Service) setWindowsPassword(ctx context.Context, hostID, name, password string) error {
	name = strings.TrimSpace(name)
	if !winNamePattern.MatchString(name) {
		return invalid("Windows 用户名不合法")
	}
	if winSystemUsers[strings.ToLower(name)] {
		return invalid("%s 是内置系统账号，面板不会修改它", name)
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	script := "$ErrorActionPreference = 'Stop'\n$n = " + psQuote(name) + "\n" +
		"if (-not (Get-LocalUser -Name $n -ErrorAction SilentlyContinue)) { Write-Output ('__FAILED__ ' + $n + ' 不存在'); exit 1 }\n" +
		psSecurePassword(password) + "\nSet-LocalUser -Name $n -Password $sec\nWrite-Output '__OK__'\n"
	_, err := s.runPS(ctx, hostID, script, 60*time.Second)
	return err
}

func (s *Service) deleteWindowsUser(ctx context.Context, hostID, name string) error {
	name = strings.TrimSpace(name)
	if !winNamePattern.MatchString(name) {
		return invalid("Windows 用户名不合法")
	}
	if winSystemUsers[strings.ToLower(name)] {
		return invalid("%s 是内置系统账号，面板不会删除它", name)
	}
	script := "$ErrorActionPreference = 'Stop'\n$n = " + psQuote(name) + "\n" +
		"if (-not (Get-LocalUser -Name $n -ErrorAction SilentlyContinue)) { Write-Output ('__FAILED__ ' + $n + ' 不存在'); exit 1 }\n" +
		"Remove-LocalUser -Name $n\nWrite-Output '__OK__'\n"
	_, err := s.runPS(ctx, hostID, script, 60*time.Second)
	return err
}

func (s *Service) createWindowsGroup(ctx context.Context, hostID, name string) error {
	name = strings.TrimSpace(name)
	if !winGroupPattern.MatchString(name) {
		return invalid("Windows 用户组名不合法")
	}
	script := "$ErrorActionPreference = 'Stop'\n$n = " + psQuote(name) + "\n" +
		"if (Get-LocalGroup -Name $n -ErrorAction SilentlyContinue) { Write-Output ('__FAILED__ ' + $n + ' 已存在'); exit 1 }\n" +
		"New-LocalGroup -Name $n | Out-Null\nWrite-Output '__OK__'\n"
	_, err := s.runPS(ctx, hostID, script, 60*time.Second)
	return err
}

func (s *Service) deleteWindowsGroup(ctx context.Context, hostID, name string) error {
	name = strings.TrimSpace(name)
	if !winGroupPattern.MatchString(name) {
		return invalid("Windows 用户组名不合法")
	}
	if winBuiltinGroups[strings.ToLower(name)] {
		return invalid("面板不会删除 Windows 内置组 %s", name)
	}
	script := "$ErrorActionPreference = 'Stop'\n$n = " + psQuote(name) + "\n" +
		"if (-not (Get-LocalGroup -Name $n -ErrorAction SilentlyContinue)) { Write-Output ('__FAILED__ ' + $n + ' 不存在'); exit 1 }\n" +
		"Remove-LocalGroup -Name $n\nWrite-Output '__OK__'\n"
	_, err := s.runPS(ctx, hostID, script, 60*time.Second)
	return err
}
