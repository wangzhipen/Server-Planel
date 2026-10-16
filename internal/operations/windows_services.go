package operations

// Windows services are listed in the column layout of systemctl list-units
// (UNIT LOAD ACTIVE SUB DESCRIPTION) so the panel parses both platforms the
// same way: Running is "active", Stopped "inactive", anything else
// "activating"; LOAD carries the start type.

// WindowsServicesListCommand prints one line per service.
func WindowsServicesListCommand() string {
	return "Get-CimInstance Win32_Service | Sort-Object Name | ForEach-Object { " +
		"$state = switch ($_.State) { 'Running' { 'active' } 'Stopped' { 'inactive' } default { 'activating' } }; " +
		"$sub = if ($_.State) { $_.State.ToLower() } else { 'unknown' }; " +
		"Write-Output ('{0}.service {1} {2} {3} {4}' -f ($_.Name -replace ' ', '_'), $_.StartMode.ToLower(), $state, $sub, $_.DisplayName) }"
}

// WindowsServiceLogsCommand prints recent Service Control Manager events
// about one service (name already PowerShell-quoted).
func WindowsServiceLogsCommand(quotedName string) string {
	return "$s = Get-Service -Name " + quotedName + " -ErrorAction Stop; $d = [regex]::Escape($s.DisplayName); " +
		"Get-WinEvent -FilterHashtable @{LogName='System'; ProviderName='Service Control Manager'} -MaxEvents 2000 -ErrorAction SilentlyContinue | " +
		"Where-Object { $_.Message -match $d } | Select-Object -First 200 | Sort-Object TimeCreated | " +
		"ForEach-Object { $_.TimeCreated.ToString('yyyy-MM-dd HH:mm:ss') + ' ' + (($_.Message -split [char]10 | ForEach-Object { $_.Trim() } | Where-Object { $_ }) -join ' ') }"
}

// WindowsServiceActionCommand changes one service (name already quoted).
func WindowsServiceActionCommand(action, quotedName string) string {
	switch action {
	case "start":
		return "Start-Service -Name " + quotedName
	case "stop":
		return "Stop-Service -Name " + quotedName + " -Force"
	case "restart", "reload":
		return "Restart-Service -Name " + quotedName + " -Force"
	case "enable":
		return "Set-Service -Name " + quotedName + " -StartupType Automatic"
	case "disable":
		return "Set-Service -Name " + quotedName + " -StartupType Disabled"
	}
	return ""
}
