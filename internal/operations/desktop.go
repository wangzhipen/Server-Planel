package operations

import (
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The "desktop" area manages the local accounts used to sign in to a remote
// desktop on Windows hosts (Linux hosts are handled by the panel over the
// host execution channel). Accounts the panel creates carry DesktopAccountTag
// as their description; only those can be changed or deleted.
const DesktopAccountTag = "server-panel-desktop"

var (
	desktopUserPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,19}$`)
	desktopActions     = map[string]bool{"accounts": false, "account_test": false, "account_create": true, "account_password": true, "account_delete": true, "rdp_enable": true}
)

// IsDesktopAccountName validates a Windows account name the panel may manage.
func IsDesktopAccountName(name string) bool {
	if !desktopUserPattern.MatchString(name) {
		return false
	}
	switch strings.ToLower(name) {
	case "administrator", "guest", "defaultaccount", "wdagutilityaccount", "system":
		return false
	}
	return true
}

func validateDesktopRequest(request protocol.OperationRequest) error {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if _, ok := desktopActions[action]; !ok {
		return ErrInvalidRequest
	}
	needsName := action != "accounts" && action != "rdp_enable"
	if needsName != (request.Name != "") || (request.Name != "" && !IsDesktopAccountName(request.Name)) {
		return ErrInvalidRequest
	}
	needsSecret := action == "account_create" || action == "account_password" || action == "account_test"
	if needsSecret != (request.Secret != "") || len(request.Secret) > 128 || strings.ContainsAny(request.Secret, "\r\n\x00") {
		return ErrInvalidRequest
	}
	return nil
}

func isDesktopMutation(action string) bool { return desktopActions[action] }

// WindowsDesktopScript is the PowerShell for one desktop-account action. The
// password is read from $env:SP_SECRET, never from the command line.
func WindowsDesktopScript(request protocol.OperationRequest) (string, error) {
	if err := validateDesktopRequest(request); err != nil {
		return "", err
	}
	name := "'" + strings.ReplaceAll(request.Name, "'", "''") + "'"
	tag := "'" + DesktopAccountTag + "'"
	// S-1-5-32-555 is "Remote Desktop Users" and S-1-5-32-545 "Users" in any
	// display language.
	owned := "$u = Get-LocalUser -Name " + name + " -ErrorAction Stop; if ($u.Description -ne " + tag + ") { throw 'not created by the panel' }; "
	secret := "$p = ConvertTo-SecureString $env:SP_SECRET -AsPlainText -Force; "
	switch strings.ToLower(request.Action) {
	case "accounts":
		return "$ErrorActionPreference = 'Stop'; $rdp = @(Get-LocalGroupMember -SID S-1-5-32-555 -ErrorAction SilentlyContinue | ForEach-Object { ($_.Name -split '\\\\')[-1] }); " +
			"$deny = (Get-ItemProperty 'HKLM:\\System\\CurrentControlSet\\Control\\Terminal Server' -Name fDenyTSConnections -ErrorAction SilentlyContinue).fDenyTSConnections; " +
			"$edition = (Get-CimInstance Win32_OperatingSystem).Caption; Write-Output ('host|' + $edition + '|' + $deny); " +
			"Get-LocalUser | ForEach-Object { Write-Output ('user|' + $_.Name + '|' + $_.Enabled + '|' + ($_.Description -eq " + tag + ") + '|' + ($rdp -contains $_.Name)) }", nil
	case "account_create":
		return "$ErrorActionPreference = 'Stop'; if (Get-LocalUser -Name " + name + " -ErrorAction SilentlyContinue) { throw 'the account already exists' }; " + secret +
			"New-LocalUser -Name " + name + " -Password $p -Description " + tag + " -PasswordNeverExpires -AccountNeverExpires | Out-Null; " +
			// A half-made account would block the next try ("already exists").
			"try { Add-LocalGroupMember -SID S-1-5-32-545 -Member " + name + " -ErrorAction SilentlyContinue; " +
			// Windows Home has no Remote Desktop Users group (and no RDP
			// server); its accounts sign in on the console screen.
			"if (Get-LocalGroup -SID S-1-5-32-555 -ErrorAction SilentlyContinue) { Add-LocalGroupMember -SID S-1-5-32-555 -Member " + name + " } } " +
			"catch { Remove-LocalUser -Name " + name + " -ErrorAction SilentlyContinue; throw }; Write-Output __OK__", nil
	case "account_password":
		return "$ErrorActionPreference = 'Stop'; " + owned + secret + "Set-LocalUser -Name " + name + " -Password $p; Enable-LocalUser -Name " + name + "; Write-Output __OK__", nil
	case "account_delete":
		return "$ErrorActionPreference = 'Stop'; " + owned + "Remove-LocalUser -Name " + name + "; Write-Output __OK__", nil
	case "account_test":
		return "$ErrorActionPreference = 'Stop'; Add-Type -AssemblyName System.DirectoryServices.AccountManagement; $c = New-Object System.DirectoryServices.AccountManagement.PrincipalContext('Machine'); " +
			"if ($c.ValidateCredentials(" + name + ", $env:SP_SECRET)) { Write-Output __VALID__ } else { Write-Output __INVALID__ }; " +
			"if (-not (Get-LocalGroup -SID S-1-5-32-555 -ErrorAction SilentlyContinue)) { Write-Output __NORDPGROUP__ }; " +
			"$rdp = @(Get-LocalGroupMember -SID S-1-5-32-555 -ErrorAction SilentlyContinue | ForEach-Object { ($_.Name -split '\\\\')[-1] }); if ($rdp -contains " + name + ") { Write-Output __RDPGROUP__ }", nil
	case "rdp_enable":
		return "$ErrorActionPreference = 'Stop'; Set-ItemProperty 'HKLM:\\System\\CurrentControlSet\\Control\\Terminal Server' -Name fDenyTSConnections -Value 0; " +
			"Set-Service -Name TermService -StartupType Automatic; Start-Service -Name TermService; Write-Output __OK__", nil
	}
	return "", ErrInvalidRequest
}
