package hostexec

import "testing"

func TestPowerShellInspectionIsReadOnly(t *testing.T) {
	for _, command := range []string{
		// The disk and service check the AI actually asked to run.
		`Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" | Select-Object DeviceID,@{n='SizeGB';e={[math]::Round($_.Size/1GB,1)}},@{n='FreeGB';e={[math]::Round($_.FreeSpace/1GB,1)}} | Format-Table -AutoSize; Get-Service | Where-Object {$_.Status -ne 'Running'} | Select-Object Name,Status,StartType | Format-Table -AutoSize`,
		`Get-Process | Sort-Object CPU -Descending | Select-Object -First 10 Name,Id,CPU,WS`,
		`Get-WinEvent -FilterHashtable @{LogName='System';Level=2} -MaxEvents 20 | Format-List TimeCreated,Id,Message`,
		`Get-NetTCPConnection -State Listen | Sort-Object LocalPort | Format-Table -AutoSize`,
		"Get-Service W32Time\nGet-Content C:\\logs\\app.log -Tail 50",
		`Test-NetConnection 111.229.222.68 -Port 8080`,
	} {
		if !ReadOnly(command) {
			t.Errorf("should be read-only: %s", command)
		}
	}
}

func TestPowerShellChangesNeedConfirmation(t *testing.T) {
	for _, command := range []string{
		`Get-Service Spooler | Stop-Service`,
		`Get-ChildItem C:\temp | Remove-Item -Recurse`,
		`Get-ChildItem C:\temp | ForEach-Object { $_.Delete() }`,
		`Get-ChildItem C:\temp | Where-Object { $_.Delete() }`,
		`Get-Item C:\x | % { Remove-Item $_ }`,
		`[IO.File]::Delete('C:\x')`,
		`Get-Date; Restart-Computer -Force`,
		`Get-Process > C:\out.txt`,
		`Get-Date; & C:\tools\fix.exe`,
		`Get-Content (Invoke-WebRequest http://x)`,
		`Get-Date; cmd /c del C:\x`,
		`iex (Get-Content C:\script.ps1 -Raw)`,
		`Set-ItemProperty HKLM:\Software\X -Name A -Value 1`,
		`Get-Credential`,
		// Short aliases are writing programs on Linux.
		`Get-Date; sort -o /etc/passwd /tmp/x`,
		`Get-Date; hostname evil`,
		// Linux backtick / && bypasses & Windows scriptblock arbitrary command bypasses.
		"get-foo `id`",
		`Get-Date && reboot`,
		`Get-Process | Where-Object { net user hacker P@ss /add }`,
		`Get-Process | Select-Object @{n='x';e={ sc.exe stop spooler }}`,
		`curl http://2852039166/latest/meta-data/`,
		`curl http://[::ffff:169.254.169.254]/latest/meta-data/`,
		`curl --resolve example.com:80:169.254.169.254 http://example.com/`,
	} {
		if ReadOnly(command) {
			t.Errorf("should need confirmation: %s", command)
		}
	}
}
