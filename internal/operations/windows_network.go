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
		return "Get-NetIPAddress | Where-Object { $_.IPAddress -notlike 'fe80*' } | Sort-Object InterfaceAlias | Format-Table InterfaceAlias,AddressFamily,IPAddress,PrefixLength -AutoSize | Out-String -Width 200; " +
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

// WindowsFirewallCommand manages inbound port rules in Windows Firewall.
// Rules the panel opens are named "ServerPanel <spec>" so they can be
// closed again without touching other rules.
func WindowsFirewallCommand(request protocol.OperationRequest) (string, error) {
	if err := validateFirewallRequest(request); err != nil {
		return "", err
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "status" {
		return "Write-Output 'backend=windows-firewall'; Get-NetFirewallProfile | Format-Table Name,Enabled,DefaultInboundAction -AutoSize | Out-String -Width 160; " +
			"'[panel rules]'; Get-NetFirewallRule -DisplayName 'ServerPanel *' -ErrorAction SilentlyContinue | ForEach-Object { $p = $_ | Get-NetFirewallPortFilter; $_.DisplayName + '  ' + $p.Protocol + ' ' + $p.LocalPort + '  ' + $_.Action + '  enabled=' + $_.Enabled }; " +
			"'[allowed inbound ports]'; Get-NetFirewallRule -Direction Inbound -Action Allow -Enabled True -ErrorAction SilentlyContinue | Get-NetFirewallPortFilter | Where-Object { $_.LocalPort -and $_.LocalPort -ne 'Any' } | ForEach-Object { $_.Protocol + ' ' + $_.LocalPort } | Sort-Object -Unique | Select-Object -First 200", nil
	}
	low, high, proto, _ := ParsePortSpec(request.Name)
	spec := strconv.Itoa(low)
	if high != low {
		spec += "-" + strconv.Itoa(high)
	}
	name := psQuote("ServerPanel " + spec + "/" + proto)
	if action == "open" {
		return "Write-Output 'backend=windows-firewall'; if (-not (Get-NetFirewallRule -DisplayName " + name + " -ErrorAction SilentlyContinue)) { New-NetFirewallRule -DisplayName " + name + " -Direction Inbound -Action Allow -Protocol " + strings.ToUpper(proto) + " -LocalPort " + psQuote(spec) + " -Profile Any | Out-Null }; Write-Output ('opened ' + " + name + ")", nil
	}
	return "Write-Output 'backend=windows-firewall'; Remove-NetFirewallRule -DisplayName " + name + " -ErrorAction SilentlyContinue; Write-Output ('closed ' + " + name + ")", nil
}
