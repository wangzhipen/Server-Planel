package operations

import (
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Windows counterparts of the network area and the firewall area. Output is
// text in the same shape the Linux commands print where the page reads it
// (the network tools' summary lines and "backend=" for the firewall).

func psQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

// WindowsNetworkCommand returns the PowerShell for one network action.
func WindowsNetworkCommand(request protocol.OperationRequest) (string, error) {
	if err := validateNetworkRequest(request); err != nil {
		return "", err
	}
	target := psQuote(strings.TrimSpace(request.Domain))
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "status":
		return "Get-NetAdapter | Sort-Object Name | Format-Table Name,Status -AutoSize | Out-String -Width 160; " +
			"Get-NetIPAddress | Where-Object { $_.IPAddress -notlike 'fe80*' } | Sort-Object InterfaceAlias | Format-Table InterfaceAlias,AddressFamily,IPAddress,PrefixLength -AutoSize | Out-String -Width 200; " +
			"Get-NetRoute -DestinationPrefix '0.0.0.0/0','::/0' -ErrorAction SilentlyContinue | Format-Table InterfaceAlias,DestinationPrefix,NextHop,RouteMetric -AutoSize | Out-String -Width 200; " +
			"Get-DnsClientServerAddress | Where-Object { $_.ServerAddresses } | Format-Table InterfaceAlias,AddressFamily,ServerAddresses -AutoSize | Out-String -Width 200", nil
	case "interfaces":
		return "Get-NetAdapter | Sort-Object Name | Format-Table Name,InterfaceDescription,Status,LinkSpeed,MacAddress -AutoSize | Out-String -Width 220; " +
			"Get-NetIPAddress | Sort-Object InterfaceAlias | Format-Table InterfaceAlias,AddressFamily,IPAddress,PrefixLength,PrefixOrigin -AutoSize | Out-String -Width 200", nil
	case "routes":
		return "Get-NetRoute | Sort-Object AddressFamily,DestinationPrefix | Format-Table AddressFamily,DestinationPrefix,NextHop,InterfaceAlias,RouteMetric -AutoSize | Out-String -Width 220", nil
	case "dns":
		return "Get-DnsClientServerAddress | Where-Object { $_.ServerAddresses } | Format-Table InterfaceAlias,AddressFamily,ServerAddresses -AutoSize | Out-String -Width 200; Get-DnsClientGlobalSetting | Format-List SuffixSearchList", nil
	case "ports":
		return "Get-NetTCPConnection -State Listen | Sort-Object LocalPort | Select-Object LocalAddress,LocalPort,OwningProcess,@{n='Process';e={(Get-Process -Id $_.OwningProcess -ErrorAction SilentlyContinue).ProcessName}} | Format-Table -AutoSize | Out-String -Width 200; " +
			"Get-NetUDPEndpoint | Sort-Object LocalPort | Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table -AutoSize | Out-String -Width 200", nil
	case "connections":
		return "Get-NetTCPConnection | Where-Object { $_.State -ne 'Listen' } | Sort-Object State,RemoteAddress | Select-Object -First 500 LocalAddress,LocalPort,RemoteAddress,RemotePort,State,OwningProcess | Format-Table -AutoSize | Out-String -Width 200", nil
	case "ping":
		return "ping -n 4 -w 2000 " + target, nil
	case "traceroute":
		return "tracert -d -h 15 -w 1000 " + target, nil
	case "lookup":
		return "'[Resolve-DnsName]'; Resolve-DnsName -Name " + target + " -ErrorAction SilentlyContinue | Where-Object { $_.IPAddress } | ForEach-Object { $_.IPAddress } | Sort-Object -Unique; " +
			"'[resolvers]'; (Get-DnsClientServerAddress | ForEach-Object { $_.ServerAddresses }) | Sort-Object -Unique", nil
	case "tcp_check":
		port := strconv.Itoa(request.Port)
		return "$t = [Diagnostics.Stopwatch]::StartNew(); $c = New-Object Net.Sockets.TcpClient; $r = 'closed'; " +
			"try { if ($c.ConnectAsync(" + target + ", " + port + ").Wait(5000) -and $c.Connected) { $r = 'open' } } catch {} finally { $c.Close() }; " +
			"Write-Output ('TCP ' + " + target + " + ':" + port + " is ' + $r + ' in ' + $t.ElapsedMilliseconds + ' ms')", nil
	case "http_check":
		scheme := strings.ToLower(strings.TrimSpace(request.Scope))
		if scheme == "" {
			scheme = "http"
		}
		host := strings.TrimSpace(request.Domain)
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		address := scheme + "://" + host
		if request.Port != 0 {
			address += ":" + strconv.Itoa(request.Port)
		}
		return "$t = [Diagnostics.Stopwatch]::StartNew(); try { $r = Invoke-WebRequest -UseBasicParsing -Method Get -TimeoutSec 10 -MaximumRedirection 0 -Uri " + psQuote(address+"/") + " -ErrorAction Stop; $code = [int]$r.StatusCode } " +
			"catch { if ($_.Exception.Response) { $code = [int]$_.Exception.Response.StatusCode } else { $code = 0; $err = $_.Exception.Message } }; " +
			"$line = 'HTTP ' + $code + ' · total ' + [math]::Round($t.Elapsed.TotalSeconds, 3) + 's'; if ($err) { $line += ' · ' + $err }; Write-Output $line", nil
	}
	return "", ErrInvalidRequest
}

// WindowsFirewallCommand manages inbound/outbound rules in Windows Defender Firewall.
// Rules created by the panel are named "ServerPanel ..." so they can be cleanly
// removed without affecting system rules, while existing system rules can be
// inspected and enabled/disabled via action="toggle".
func WindowsFirewallCommand(request protocol.OperationRequest) (string, error) {
	if err := validateFirewallRequest(request); err != nil {
		return "", err
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "status" {
		return "Write-Output 'backend=windows-firewall'; " +
			"Get-NetFirewallProfile | Format-Table Name,Enabled,DefaultInboundAction,DefaultOutboundAction -AutoSize | Out-String -Width 180; " +
			"$ports = @{}; Get-NetFirewallPortFilter -ErrorAction SilentlyContinue | ForEach-Object { $ports[$_.InstanceID] = $_ }; " +
			"$addrs = @{}; Get-NetFirewallAddressFilter -ErrorAction SilentlyContinue | ForEach-Object { $addrs[$_.InstanceID] = $_ }; " +
			"Write-Output '[panel rules]'; " +
			"Get-NetFirewallRule -DisplayName 'ServerPanel *' -ErrorAction SilentlyContinue | ForEach-Object { " +
			"$p = $ports[$_.Name]; $a = $addrs[$_.Name]; " +
			"$proto = if ($p) { $p.Protocol } else { 'Any' }; $lport = if ($p) { ($p.LocalPort -join ',') } else { 'Any' }; $raddr = if ($a) { ($a.RemoteAddress -join ',') } else { 'Any' }; " +
			"Write-Output ('RULE|' + $_.Name + '|' + $_.DisplayName + '|' + $_.Direction + '|' + $_.Action + '|' + $proto + '|' + $lport + '|' + $raddr + '|' + $_.Enabled + '|panel') }; " +
			"Write-Output '[system rules]'; " +
			"Get-NetFirewallRule -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -notlike 'ServerPanel *' -and $_.Direction -eq 'Inbound' } | ForEach-Object { " +
			"$p = $ports[$_.Name]; if ($p -and $p.LocalPort -and $p.LocalPort -ne 'Any' -and $p.LocalPort -notlike 'RPC*') { " +
			"$a = $addrs[$_.Name]; $raddr = if ($a) { ($a.RemoteAddress -join ',') } else { 'Any' }; " +
			"[pscustomobject]@{ Enabled = ($_.Enabled -eq 'True'); Line = ('RULE|' + $_.Name + '|' + $_.DisplayName + '|' + $_.Direction + '|' + $_.Action + '|' + $p.Protocol + '|' + ($p.LocalPort -join ',') + '|' + $raddr + '|' + $_.Enabled + '|system') } } " +
			"} | Sort-Object @{e={$_.Enabled};Descending=$true} | Select-Object -First 60 | ForEach-Object { $_.Line }", nil
	}
	if action == "toggle" {
		ruleName := psQuote(strings.TrimSpace(request.Name))
		if strings.EqualFold(strings.TrimSpace(request.Scope), "enable") {
			return "Write-Output 'backend=windows-firewall'; Enable-NetFirewallRule -Name " + ruleName + " -ErrorAction Stop; Write-Output ('enabled ' + " + ruleName + ")", nil
		}
		return "Write-Output 'backend=windows-firewall'; Disable-NetFirewallRule -Name " + ruleName + " -ErrorAction Stop; Write-Output ('disabled ' + " + ruleName + ")", nil
	}
	low, high, proto, _ := ParsePortSpec(request.Name)
	spec := strconv.Itoa(low)
	if high != low {
		spec += "-" + strconv.Itoa(high)
	}
	direction := "Inbound"
	if strings.EqualFold(strings.TrimSpace(request.Scope), "outbound") {
		direction = "Outbound"
	}
	fwAction := "Allow"
	if action == "block" {
		fwAction = "Block"
	}
	remote := strings.TrimSpace(request.Domain)
	displayName := "ServerPanel " + spec + "/" + proto
	if direction == "Outbound" || fwAction == "Block" || remote != "" {
		parts := []string{"ServerPanel", direction, fwAction, spec + "/" + proto}
		if remote != "" {
			parts = append(parts, "from", remote)
		}
		displayName = strings.Join(parts, " ")
	}
	name := psQuote(displayName)
	if action == "open" || action == "block" {
		remoteArg := ""
		if remote != "" {
			remoteArg = " -RemoteAddress " + psQuote(remote)
		}
		return "Write-Output 'backend=windows-firewall'; if (-not (Get-NetFirewallRule -DisplayName " + name + " -ErrorAction SilentlyContinue)) { " +
			"New-NetFirewallRule -DisplayName " + name + " -Direction " + direction + " -Action " + fwAction + " -Protocol " + strings.ToUpper(proto) + " -LocalPort " + psQuote(spec) + remoteArg + " -Profile Any | Out-Null }; " +
			"Write-Output ('" + action + " ' + " + name + ")", nil
	}
	legacyName := psQuote("ServerPanel " + spec + "/" + proto)
	return "Write-Output 'backend=windows-firewall'; Remove-NetFirewallRule -DisplayName " + name + " -ErrorAction SilentlyContinue; " +
		"if (" + name + " -ne " + legacyName + ") { Remove-NetFirewallRule -DisplayName " + legacyName + " -ErrorAction SilentlyContinue }; " +
		"Write-Output ('closed ' + " + name + ")", nil
}
