// Package wgadmin manages WireGuard on a Linux host through wg-quick
// configuration files in /etc/wireguard: interfaces the panel creates, the
// clients (peers) of each, starting and stopping them.
//
// The host keeps every private key. A new client's configuration, which
// holds its private key, is returned once when the client is added and is
// not kept anywhere; reading status never returns a private or preshared key.
package wgadmin

import (
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Problem is a mistake the operator can fix.
type Problem string

func (p Problem) Error() string { return string(p) }

var (
	ifaceName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,14}$`)
	peerName  = regexp.MustCompile(`^[\p{L}\p{N} _.@-]{1,40}$`)
	publicKey = regexp.MustCompile(`^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$`)
	endpoint  = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}:[0-9]{1,5}$|^\[[0-9a-fA-F:]+\]:[0-9]{1,5}$`)
)

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

const needWG = `command -v wg >/dev/null 2>&1 && command -v wg-quick >/dev/null 2>&1 || { echo '__FAILED__ 主机上没有安装 WireGuard（可在应用商店安装）'; exit 0; }`

// Peer is one client of an interface.
type Peer struct {
	Name            string `json:"name"`
	PublicKey       string `json:"publicKey"`
	AllowedIPs      string `json:"allowedIps"`
	Endpoint        string `json:"endpoint,omitempty"`
	LatestHandshake int64  `json:"latestHandshake,omitempty"`
	RX              int64  `json:"rx,omitempty"`
	TX              int64  `json:"tx,omitempty"`
}

// Interface is one wg-quick configuration.
type Interface struct {
	Name       string `json:"name"`
	Address    string `json:"address"`
	ListenPort int    `json:"listenPort,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	DNS        string `json:"dns,omitempty"`
	PublicKey  string `json:"publicKey,omitempty"`
	Active     bool   `json:"active"`
	Enabled    bool   `json:"enabled"`
	Peers      []Peer `json:"peers"`
}

// Status is WireGuard on a host.
type Status struct {
	Installed  bool        `json:"installed"`
	Interfaces []Interface `json:"interfaces"`
}

// StatusScript prints the configurations without their keys, the live state
// and each interface's public key.
func StatusScript() string {
	return `command -v wg >/dev/null 2>&1 || { echo __NO_WG__; exit 0; }
for f in /etc/wireguard/*.conf; do
  [ -f "$f" ] || continue
  n=$(basename "$f" .conf)
  echo "__CONF__ $n"
  sed -e '/^[[:space:]]*PrivateKey/d' -e '/^[[:space:]]*PresharedKey/d' "$f"
  echo "__STATE__ $(systemctl is-active "wg-quick@$n" 2>/dev/null | head -1) $(systemctl is-enabled "wg-quick@$n" 2>/dev/null | head -1)"
  k=$(sed -n 's/^[[:space:]]*PrivateKey[[:space:]]*=[[:space:]]*//p' "$f" | head -1)
  [ -n "$k" ] && echo "__PUB__ $(printf '%s' "$k" | wg pubkey 2>/dev/null)"
done
echo __DUMP__
wg show all dump 2>/dev/null | awk 'NF==5{$2="-"} NF==9{$3="-"} {print}'
exit 0`
}

// ParseStatus reads StatusScript's output.
func ParseStatus(output string) Status {
	if strings.Contains(output, "__NO_WG__") {
		return Status{Interfaces: []Interface{}}
	}
	status := Status{Installed: true, Interfaces: []Interface{}}
	byName := map[string]*Interface{}
	var current *Interface
	var peer *Peer
	dump := false
	flushPeer := func() {
		if current != nil && peer != nil && peer.PublicKey != "" {
			current.Peers = append(current.Peers, *peer)
		}
		peer = nil
	}
	var order []string
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "__CONF__ "):
			flushPeer()
			name := strings.TrimSpace(strings.TrimPrefix(line, "__CONF__ "))
			current = &Interface{Name: name, Peers: []Peer{}}
			byName[name] = current
			order = append(order, name)
			continue
		case strings.HasPrefix(line, "__STATE__"):
			flushPeer()
			if current != nil {
				fields := strings.Fields(strings.TrimPrefix(line, "__STATE__"))
				current.Active = len(fields) > 0 && fields[0] == "active"
				current.Enabled = len(fields) > 1 && fields[1] == "enabled"
			}
			continue
		case strings.HasPrefix(line, "__PUB__ "):
			if current != nil {
				current.PublicKey = strings.TrimSpace(strings.TrimPrefix(line, "__PUB__ "))
			}
			continue
		case line == "__DUMP__":
			flushPeer()
			current = nil
			dump = true
			continue
		}
		if dump {
			fields := strings.Fields(line)
			target := byName[firstField(fields)]
			if target == nil {
				continue
			}
			switch len(fields) {
			case 5:
				target.Active = true
				if target.PublicKey == "" {
					target.PublicKey = fields[2]
				}
			case 9:
				for i := range target.Peers {
					if target.Peers[i].PublicKey == fields[1] {
						p := &target.Peers[i]
						if fields[3] != "(none)" {
							p.Endpoint = fields[3]
						}
						p.LatestHandshake, _ = strconv.ParseInt(fields[5], 10, 64)
						p.RX, _ = strconv.ParseInt(fields[6], 10, 64)
						p.TX, _ = strconv.ParseInt(fields[7], 10, 64)
					}
				}
			}
			continue
		}
		if current == nil || line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			flushPeer()
			if strings.EqualFold(line, "[Peer]") {
				peer = &Peer{}
			}
			continue
		}
		key, value, ok := strings.Cut(strings.TrimLeft(line, "# "), "=")
		if !ok {
			continue
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		comment := strings.HasPrefix(line, "#")
		if peer != nil {
			switch {
			case comment && key == "name":
				peer.Name = value
			case !comment && key == "publickey":
				peer.PublicKey = value
			case !comment && key == "allowedips":
				peer.AllowedIPs = value
			}
			continue
		}
		switch {
		case comment && key == "sp-endpoint":
			current.Endpoint = value
		case comment && key == "sp-dns":
			current.DNS = value
		case !comment && key == "address":
			current.Address = value
		case !comment && key == "listenport":
			current.ListenPort, _ = strconv.Atoi(value)
		}
	}
	flushPeer()
	for _, name := range order {
		status.Interfaces = append(status.Interfaces, *byName[name])
	}
	return status
}

func firstField(fields []string) string {
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// Find returns the interface called name.
func (s Status) Find(name string) (Interface, bool) {
	for _, item := range s.Interfaces {
		if item.Name == name {
			return item, true
		}
	}
	return Interface{}, false
}

// NewInterface is what creating an interface needs.
type NewInterface struct {
	Name     string `json:"name"`
	Address  string `json:"address"`  // the server's address and the network, e.g. 10.8.0.1/24
	Port     int    `json:"port"`     // UDP port to listen on
	Endpoint string `json:"endpoint"` // the host:port clients connect to
	DNS      string `json:"dns"`      // DNS servers for clients, optional
	NAT      bool   `json:"nat"`      // let clients reach the internet through this host
}

var dnsList = regexp.MustCompile(`^[0-9a-fA-F.:]+(\s*,\s*[0-9a-fA-F.:]+)*$`)

// Check normalises a new interface.
func (n *NewInterface) Check(status Status) error {
	n.Name, n.Address, n.Endpoint, n.DNS = strings.TrimSpace(n.Name), strings.TrimSpace(n.Address), strings.TrimSpace(n.Endpoint), strings.TrimSpace(n.DNS)
	if !ifaceName.MatchString(n.Name) {
		return Problem("接口名只能用小写字母、数字、- 和 _，以字母开头，最多 15 个字符，例如 wg0")
	}
	if _, exists := status.Find(n.Name); exists {
		return Problem("已有同名接口")
	}
	v4, v6, _ := strings.Cut(n.Address, ",")
	prefix, err := netip.ParsePrefix(strings.TrimSpace(v4))
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 16 || prefix.Bits() > 30 || prefix.Addr() == prefix.Masked().Addr() {
		return Problem("地址需写成服务端地址加网段，例如 10.8.0.1/24（/16 到 /30）")
	}
	n.Address = prefix.String()
	if v6 = strings.TrimSpace(v6); v6 != "" {
		six, err := netip.ParsePrefix(v6)
		if err != nil || !six.Addr().Is6() || six.Addr().Is4In6() || six.Bits() < 48 || six.Bits() > 96 || six.Addr() == six.Masked().Addr() {
			return Problem("IPv6 地址段需写成服务端地址加网段，例如 fd42:8::1/64（/48 到 /96），放在 IPv4 之后用逗号分开")
		}
		for _, other := range status.Interfaces {
			if existing, ok := secondPrefix(other.Address); ok && existing.Masked().Overlaps(six.Masked()) {
				return Problem("这个 IPv6 网段与接口 " + other.Name + " 重叠")
			}
		}
		n.Address += ", " + six.String()
	}
	for _, other := range status.Interfaces {
		if existing, err := netip.ParsePrefix(firstAddress(other.Address)); err == nil && existing.Masked().Overlaps(prefix.Masked()) {
			return Problem("这个网段与接口 " + other.Name + " 重叠")
		}
		if other.ListenPort == n.Port {
			return Problem("这个端口已被接口 " + other.Name + " 使用")
		}
	}
	if n.Port < 1 || n.Port > 65535 {
		return Problem("端口需在 1 到 65535 之间")
	}
	if !endpoint.MatchString(n.Endpoint) {
		return Problem("连接地址需写成 域名或IP:端口，例如 1.2.3.4:51820")
	}
	if n.DNS != "" && !dnsList.MatchString(n.DNS) {
		return Problem("DNS 需是用逗号分开的 IP 地址")
	}
	return nil
}

func firstAddress(value string) string {
	first, _, _ := strings.Cut(value, ",")
	return strings.TrimSpace(first)
}

// secondPrefix is an interface's IPv6 network, when it has one.
func secondPrefix(value string) (netip.Prefix, bool) {
	for _, part := range strings.Split(value, ",") {
		if prefix, err := netip.ParsePrefix(strings.TrimSpace(part)); err == nil && prefix.Addr().Is6() && !prefix.Addr().Is4In6() {
			return prefix, true
		}
	}
	return netip.Prefix{}, false
}

// PeerV6 is the IPv6 address a client with IPv4 address v4 gets: the same
// host number in the interface's IPv6 network.
func PeerV6(iface Interface, v4 netip.Addr) (netip.Addr, bool) {
	six, ok := secondPrefix(iface.Address)
	four, err := netip.ParsePrefix(firstAddress(iface.Address))
	if !ok || err != nil || !v4.Is4() {
		return netip.Addr{}, false
	}
	a, n := v4.As4(), four.Masked().Addr().As4()
	offset := (uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])) - (uint32(n[0])<<24 | uint32(n[1])<<16 | uint32(n[2])<<8 | uint32(n[3]))
	raw := six.Masked().Addr().As16()
	value := uint32(raw[12])<<24 | uint32(raw[13])<<16 | uint32(raw[14])<<8 | uint32(raw[15])
	value += offset
	raw[12], raw[13], raw[14], raw[15] = byte(value>>24), byte(value>>16), byte(value>>8), byte(value)
	address := netip.AddrFrom16(raw)
	return address, six.Contains(address)
}

// CreateScript writes and starts a new interface. It prints __OK__, maybe
// __WARN__ lines, or __FAILED__ and a reason.
func CreateScript(n NewInterface) string {
	prefix := netip.MustParsePrefix(firstAddress(n.Address))
	subnet := prefix.Masked().String()
	conf := "/etc/wireguard/" + n.Name + ".conf"
	var b strings.Builder
	b.WriteString(needWG + "\n")
	b.WriteString("C=" + quote(conf) + "; N=" + quote(n.Name) + "\n")
	b.WriteString(`[ -e "$C" ] && { echo '__FAILED__ 已有同名接口'; exit 0; }` + "\n")
	b.WriteString("umask 077; mkdir -p /etc/wireguard\n")
	b.WriteString(`K=$(wg genkey) || { echo '__FAILED__ 生成密钥失败'; exit 0; }` + "\n")
	b.WriteString(`OUT=$(ip -4 route show default 2>/dev/null | awk '{for(i=1;i<NF;i++) if($i=="dev"){print $(i+1); exit}}')` + "\n")
	b.WriteString("{\n  echo '[Interface]'\n")
	b.WriteString("  echo " + quote("# SP-Endpoint = "+n.Endpoint) + "\n")
	if n.DNS != "" {
		b.WriteString("  echo " + quote("# SP-DNS = "+n.DNS) + "\n")
	}
	b.WriteString("  echo " + quote("Address = "+n.Address) + "\n")
	b.WriteString("  echo " + quote(fmt.Sprintf("ListenPort = %d", n.Port)) + "\n")
	b.WriteString(`  echo "PrivateKey = $K"` + "\n")
	if n.NAT {
		b.WriteString(`  if [ -n "$OUT" ] && command -v iptables >/dev/null 2>&1; then` + "\n")
		b.WriteString(`    echo "PostUp = iptables -t nat -A POSTROUTING -s ` + subnet + ` -o $OUT -j MASQUERADE; iptables -I FORWARD -i %i -j ACCEPT; iptables -I FORWARD -o %i -j ACCEPT"` + "\n")
		b.WriteString(`    echo "PostDown = iptables -t nat -D POSTROUTING -s ` + subnet + ` -o $OUT -j MASQUERADE; iptables -D FORWARD -i %i -j ACCEPT; iptables -D FORWARD -o %i -j ACCEPT"` + "\n")
		b.WriteString("  fi\n")
		if six, ok := secondPrefix(n.Address); ok {
			subnet6 := six.Masked().String()
			b.WriteString(`  if [ -n "$OUT" ] && command -v ip6tables >/dev/null 2>&1; then` + "\n")
			b.WriteString(`    echo "PostUp = ip6tables -t nat -A POSTROUTING -s ` + subnet6 + ` -o $OUT -j MASQUERADE; ip6tables -I FORWARD -i %i -j ACCEPT; ip6tables -I FORWARD -o %i -j ACCEPT"` + "\n")
			b.WriteString(`    echo "PostDown = ip6tables -t nat -D POSTROUTING -s ` + subnet6 + ` -o $OUT -j MASQUERADE; ip6tables -D FORWARD -i %i -j ACCEPT; ip6tables -D FORWARD -o %i -j ACCEPT"` + "\n")
			b.WriteString("  fi\n")
		}
	}
	b.WriteString(`} > "$C" && chmod 600 "$C" || { rm -f "$C"; echo '__FAILED__ 写入配置失败'; exit 0; }` + "\n")
	if n.NAT {
		b.WriteString(`printf 'net.ipv4.ip_forward = 1\n' > /etc/sysctl.d/99-sp-wireguard.conf; sysctl -q -w net.ipv4.ip_forward=1 >/dev/null 2>&1` + "\n")
		if _, ok := secondPrefix(n.Address); ok {
			b.WriteString(`printf 'net.ipv6.conf.all.forwarding = 1\n' >> /etc/sysctl.d/99-sp-wireguard.conf; sysctl -q -w net.ipv6.conf.all.forwarding=1 >/dev/null 2>&1` + "\n")
		}
		b.WriteString(`[ -n "$OUT" ] || echo '__WARN__ 没有找到默认路由的网卡，未设置转发上网'` + "\n")
		b.WriteString(`if [ -n "$OUT" ] && ! command -v iptables >/dev/null 2>&1; then if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then firewall-cmd -q --permanent --add-masquerade; firewall-cmd -q --add-masquerade; else echo '__WARN__ 主机上没有 iptables，未设置转发上网'; fi; fi` + "\n")
	}
	port := strconv.Itoa(n.Port)
	b.WriteString(`if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q 'Status: active'; then ufw allow ` + port + `/udp >/dev/null && echo '__WARN__ 已在 ufw 放行 UDP ` + port + `'; fi` + "\n")
	b.WriteString(`if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then firewall-cmd -q --permanent --add-port=` + port + `/udp; firewall-cmd -q --add-port=` + port + `/udp; firewall-cmd -q --permanent --zone=trusted --add-interface="$N"; firewall-cmd -q --zone=trusted --add-interface="$N" 2>/dev/null; echo '__WARN__ 已在 firewalld 放行 UDP ` + port + `'; fi` + "\n")
	b.WriteString(upCommand + "\n")
	return b.String()
}

const upCommand = `if command -v systemctl >/dev/null 2>&1; then systemctl enable --now "wg-quick@$N" 2>&1 | tail -3; else wg-quick up "$N" 2>&1 | tail -3; fi
wg show "$N" >/dev/null 2>&1 && echo __OK__ || echo '__FAILED__ 接口没有启动起来，请查看上面的输出'`

// StateScript starts (up) or stops (down) an interface, also turning its
// start at boot on or off; restart restarts it.
func StateScript(name, action string) (string, error) {
	if !ifaceName.MatchString(name) {
		return "", Problem("接口名不正确")
	}
	head := needWG + "\nN=" + quote(name) + "\n" + `[ -f "/etc/wireguard/$N.conf" ] || { echo '__FAILED__ 没有这个接口'; exit 0; }` + "\n"
	switch action {
	case "up":
		return head + upCommand, nil
	case "down":
		return head + `if command -v systemctl >/dev/null 2>&1; then systemctl disable --now "wg-quick@$N" 2>&1 | tail -3; fi
wg show "$N" >/dev/null 2>&1 && wg-quick down "$N" 2>&1 | tail -3
wg show "$N" >/dev/null 2>&1 && echo '__FAILED__ 接口没有停下来' || echo __OK__`, nil
	case "restart":
		return head + `if command -v systemctl >/dev/null 2>&1; then systemctl restart "wg-quick@$N" 2>&1 | tail -3; else wg-quick down "$N" >/dev/null 2>&1; wg-quick up "$N" 2>&1 | tail -3; fi
wg show "$N" >/dev/null 2>&1 && echo __OK__ || echo '__FAILED__ 接口没有启动起来，请查看上面的输出'`, nil
	case "delete":
		return head + `if command -v systemctl >/dev/null 2>&1; then systemctl disable --now "wg-quick@$N" >/dev/null 2>&1; fi
wg show "$N" >/dev/null 2>&1 && wg-quick down "$N" >/dev/null 2>&1
mv -f "/etc/wireguard/$N.conf" "/etc/wireguard/$N.conf.sp-deleted-$(date +%Y%m%d%H%M%S)" && echo __OK__`, nil
	}
	return "", Problem("invalid action")
}

// NewPeer is what adding a client needs.
type NewPeer struct {
	Interface  string `json:"interface"`
	Name       string `json:"name"`
	Address    string `json:"address"`    // optional; the next free address otherwise
	AllTraffic bool   `json:"allTraffic"` // send all the client's traffic through the tunnel
}

// Check normalises a new client against its interface and returns the
// address it gets.
func (p *NewPeer) Check(status Status) (Interface, netip.Addr, error) {
	p.Name, p.Address = strings.TrimSpace(p.Name), strings.TrimSpace(p.Address)
	iface, ok := status.Find(p.Interface)
	if !ok {
		return Interface{}, netip.Addr{}, Problem("没有这个接口")
	}
	if !peerName.MatchString(p.Name) {
		return Interface{}, netip.Addr{}, Problem("客户端名称最多 40 个字，可用字母、数字、空格和 . _ @ -")
	}
	for _, peer := range iface.Peers {
		if peer.Name == p.Name {
			return Interface{}, netip.Addr{}, Problem("已有同名客户端")
		}
	}
	if iface.Endpoint == "" {
		return Interface{}, netip.Addr{}, Problem("这个接口不是面板创建的，没有记录连接地址，不能在这里添加客户端")
	}
	prefix, err := netip.ParsePrefix(firstAddress(iface.Address))
	if err != nil || !prefix.Addr().Is4() {
		return Interface{}, netip.Addr{}, Problem("接口地址不是 IPv4 网段")
	}
	used := map[netip.Addr]bool{prefix.Addr(): true}
	for _, peer := range iface.Peers {
		for _, allowed := range strings.Split(peer.AllowedIPs, ",") {
			if address, err := netip.ParsePrefix(strings.TrimSpace(allowed)); err == nil {
				used[address.Addr()] = true
			}
		}
	}
	network := prefix.Masked()
	broadcast := lastAddress(network)
	if p.Address != "" {
		address, err := netip.ParseAddr(p.Address)
		if err != nil || !network.Contains(address) || address == network.Addr() || address == broadcast {
			return Interface{}, netip.Addr{}, Problem("客户端地址需在接口网段 " + network.String() + " 内")
		}
		if used[address] {
			return Interface{}, netip.Addr{}, Problem("这个地址已被使用")
		}
		return iface, address, nil
	}
	for address := network.Addr().Next(); network.Contains(address) && address != broadcast; address = address.Next() {
		if !used[address] {
			return iface, address, nil
		}
	}
	return Interface{}, netip.Addr{}, Problem("网段里已没有空闲地址")
}

func lastAddress(network netip.Prefix) netip.Addr {
	raw := network.Addr().As4()
	value := uint32(raw[0])<<24 | uint32(raw[1])<<16 | uint32(raw[2])<<8 | uint32(raw[3])
	value |= (1 << (32 - network.Bits())) - 1
	return netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
}

// AddPeerScript adds a client and prints __CLIENT__ followed by the
// client's configuration.
func AddPeerScript(iface Interface, peer NewPeer, address netip.Addr) string {
	allowed := firstAddress(iface.Address)
	if prefix, err := netip.ParsePrefix(allowed); err == nil {
		allowed = prefix.Masked().String()
	}
	v6, dual := PeerV6(iface, address)
	if dual {
		if six, ok := secondPrefix(iface.Address); ok {
			allowed += ", " + six.Masked().String()
		}
	}
	if peer.AllTraffic {
		allowed = "0.0.0.0/0"
		if dual {
			allowed += ", ::/0"
		}
	}
	v4 := address.String() + "/32"
	ip := v4
	if dual {
		ip += ", " + v6.String() + "/128"
	}
	var b strings.Builder
	b.WriteString(needWG + "\n")
	b.WriteString("C=" + quote("/etc/wireguard/"+iface.Name+".conf") + "; N=" + quote(iface.Name) + "\n")
	b.WriteString(`[ -f "$C" ] || { echo '__FAILED__ 没有这个接口'; exit 0; }` + "\n")
	b.WriteString(`grep -Eq '^[[:space:]]*AllowedIPs[[:space:]]*=[[:space:]]*` + regexp.QuoteMeta(v4) + `[[:space:]]*(,|$)' "$C" && { echo '__FAILED__ 这个地址已被使用'; exit 0; }` + "\n")
	b.WriteString("umask 077\n")
	b.WriteString(`SK=$(sed -n 's/^[[:space:]]*PrivateKey[[:space:]]*=[[:space:]]*//p' "$C" | head -1); SP=$(printf '%s' "$SK" | wg pubkey)` + "\n")
	b.WriteString(`CK=$(wg genkey); CP=$(printf '%s' "$CK" | wg pubkey); PSK=$(wg genpsk)` + "\n")
	b.WriteString(`[ -n "$SP" ] && [ -n "$CP" ] && [ -n "$PSK" ] || { echo '__FAILED__ 生成密钥失败'; exit 0; }` + "\n")
	b.WriteString(`printf '\n[Peer]\n# Name = %s\nPublicKey = %s\nPresharedKey = %s\nAllowedIPs = %s\n' ` + quote(peer.Name) + ` "$CP" "$PSK" ` + quote(ip) + ` >> "$C" || { echo '__FAILED__ 写入配置失败'; exit 0; }` + "\n")
	b.WriteString(`if wg show "$N" >/dev/null 2>&1; then P=$(mktemp); printf '%s\n' "$PSK" > "$P"; wg set "$N" peer "$CP" preshared-key "$P" allowed-ips ` + quote(strings.ReplaceAll(ip, " ", "")) + `; rm -f "$P"; fi` + "\n")
	b.WriteString("echo __CLIENT__\n")
	b.WriteString(`printf '[Interface]\nPrivateKey = %s\nAddress = %s\n' "$CK" ` + quote(ip) + "\n")
	if iface.DNS != "" {
		b.WriteString(`printf 'DNS = %s\n' ` + quote(iface.DNS) + "\n")
	}
	b.WriteString(`printf '\n[Peer]\nPublicKey = %s\nPresharedKey = %s\nEndpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = 25\n' "$SP" "$PSK" ` + quote(iface.Endpoint) + " " + quote(allowed) + "\n")
	return b.String()
}

// AdoptScript lets the panel manage an interface it did not create (an
// existing wg0.conf): it records the address clients connect to, and
// optionally their DNS, as comments in the [Interface] section, which is
// all adding clients needs. Nothing else in the file changes.
func AdoptScript(name, connect, dns string) (string, error) {
	connect, dns = strings.TrimSpace(connect), strings.TrimSpace(dns)
	switch {
	case !ifaceName.MatchString(name):
		return "", Problem("接口名不正确")
	case !endpoint.MatchString(connect):
		return "", Problem("连接地址需写成 域名或IP:端口，例如 1.2.3.4:51820")
	case dns != "" && !dnsList.MatchString(dns):
		return "", Problem("DNS 需是用逗号分开的 IP 地址")
	}
	lines := "# SP-Endpoint = " + connect
	if dns != "" {
		lines += "\\n# SP-DNS = " + dns
	}
	return needWG + "\nC=" + quote("/etc/wireguard/"+name+".conf") + "\n" +
		`[ -f "$C" ] || { echo '__FAILED__ 没有这个接口'; exit 0; }` + "\n" +
		`grep -qi '^[[:space:]]*\[Interface\]' "$C" || { echo '__FAILED__ 配置里没有 [Interface] 段'; exit 0; }` + "\n" +
		`cp -p "$C" "$C.sp-before-adopt" && T=$(mktemp "$C.XXXXXX") || { echo '__FAILED__ 无法备份配置'; exit 0; }` + "\n" +
		`awk -v add=` + quote(lines) + ` 'BEGIN{IGNORECASE=1} /^[[:space:]]*#[[:space:]]*SP-(Endpoint|DNS)[[:space:]]*=/{next} {print} !done && /^[[:space:]]*\[Interface\]/{print add; done=1}' "$C" > "$T" && chmod 600 "$T" && mv -f "$T" "$C" && echo __OK__ || { rm -f "$T"; echo '__FAILED__ 写入配置失败'; }` + "\n", nil
}

// ClientConfig reads AddPeerScript's output.
func ClientConfig(output string) (string, bool) {
	_, config, ok := strings.Cut(output, "__CLIENT__\n")
	if !ok || !strings.Contains(config, "PrivateKey = ") {
		return "", false
	}
	return strings.TrimSpace(config) + "\n", true
}

// RemovePeerScript removes the client with key from an interface.
func RemovePeerScript(name, key string) (string, error) {
	if !ifaceName.MatchString(name) || !publicKey.MatchString(key) {
		return "", Problem("接口或客户端不正确")
	}
	return needWG + "\nC=" + quote("/etc/wireguard/"+name+".conf") + "; N=" + quote(name) + "; K=" + quote(key) + `
[ -f "$C" ] || { echo '__FAILED__ 没有这个接口'; exit 0; }
umask 077
awk -v k="$K" 'function flush() { if (blk != "" && !drop) printf "%s", blk; blk = ""; drop = 0 }
/^[[:space:]]*\[/ { flush() }
{ blk = blk $0 "\n"; line = $0; gsub(/[[:space:]]/, "", line); if (line == "PublicKey=" k) drop = 1 }
END { flush() }' "$C" > "$C.sp-new" && chmod 600 "$C.sp-new" && mv -f "$C.sp-new" "$C" || { rm -f "$C.sp-new"; echo '__FAILED__ 写入配置失败'; exit 0; }
wg show "$N" >/dev/null 2>&1 && wg set "$N" peer "$K" remove
echo __OK__`, nil
}

// Outcome reads a change script's output: the warnings it printed and
// whether it failed.
func Outcome(output string) (warnings []string, failure string, ok bool) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if reason, found := strings.CutPrefix(line, "__FAILED__ "); found {
			return warnings, reason, false
		}
		if warning, found := strings.CutPrefix(line, "__WARN__ "); found {
			warnings = append(warnings, warning)
		}
		if line == "__OK__" {
			ok = true
		}
	}
	if !ok {
		lines := strings.Split(strings.TrimSpace(output), "\n")
		return warnings, strings.TrimSpace(lines[len(lines)-1]), false
	}
	sort.Strings(warnings)
	return warnings, "", true
}
