package wgadmin

import (
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const serverKey = "SsSsSsSsSsSsSsSsSsSsSsSsSsSsSsSsSsSsSsSsSsA="
const clientKey = "CcCcCcCcCcCcCcCcCcCcCcCcCcCcCcCcCcCcCcCcCcA="

const sample = `__CONF__ wg0
[Interface]
# SP-Endpoint = 1.2.3.4:51820
# SP-DNS = 1.1.1.1
Address = 10.8.0.1/24
ListenPort = 51820
PostUp = iptables -t nat -A POSTROUTING -s 10.8.0.0/24 -o eth0 -j MASQUERADE

[Peer]
# Name = phone
PublicKey = ` + clientKey + `
AllowedIPs = 10.8.0.2/32

[Peer]
PublicKey = PpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpA=
AllowedIPs = 10.8.0.4/32
__STATE__ active enabled
__PUB__ ` + serverKey + `
__CONF__ office
[Interface]
Address = 10.9.0.1/24
__STATE__ inactive disabled
__DUMP__
wg0 - ` + serverKey + ` 51820 off
wg0 ` + clientKey + ` - 5.6.7.8:4000 10.8.0.2/32 1700000000 100 200 off
`

func TestParseStatus(t *testing.T) {
	status := ParseStatus(sample)
	if !status.Installed || len(status.Interfaces) != 2 {
		t.Fatalf("%+v", status)
	}
	wg0 := status.Interfaces[0]
	if wg0.Endpoint != "1.2.3.4:51820" || wg0.DNS != "1.1.1.1" || wg0.ListenPort != 51820 || !wg0.Active || !wg0.Enabled || wg0.PublicKey != serverKey || len(wg0.Peers) != 2 {
		t.Fatalf("%+v", wg0)
	}
	if peer := wg0.Peers[0]; peer.Name != "phone" || peer.Endpoint != "5.6.7.8:4000" || peer.RX != 100 || peer.TX != 200 || peer.LatestHandshake != 1700000000 {
		t.Fatalf("%+v", peer)
	}
	if status.Interfaces[1].Active || status.Interfaces[1].Endpoint != "" {
		t.Fatalf("%+v", status.Interfaces[1])
	}
	if ParseStatus("__NO_WG__").Installed {
		t.Fatal("installed")
	}
}

func TestChecks(t *testing.T) {
	status := ParseStatus(sample)
	var problem Problem
	for _, item := range []NewInterface{
		{Name: "wg0", Address: "10.7.0.1/24", Port: 51821, Endpoint: "a.b:1"},
		{Name: "Wg1", Address: "10.7.0.1/24", Port: 51821, Endpoint: "a.b:1"},
		{Name: "wg1", Address: "10.8.5.1/16", Port: 51821, Endpoint: "a.b:1"},
		{Name: "wg1", Address: "10.7.0.0/24", Port: 51821, Endpoint: "a.b:1"},
		{Name: "wg1", Address: "10.7.0.1/24", Port: 51820, Endpoint: "a.b:1"},
		{Name: "wg1", Address: "10.7.0.1/24", Port: 51821, Endpoint: "a b:1"},
		{Name: "wg1", Address: "10.7.0.1/24", Port: 51821, Endpoint: "a.b:1", DNS: "1.1.1.1; rm"},
	} {
		if err := item.Check(status); !errors.As(err, &problem) {
			t.Fatalf("%+v accepted", item)
		}
	}
	good := NewInterface{Name: "wg1", Address: "10.7.0.1/24", Port: 51821, Endpoint: "vpn.example.com:51821", DNS: "1.1.1.1, 8.8.8.8", NAT: true}
	if err := good.Check(status); err != nil {
		t.Fatal(err)
	}
	peer := NewPeer{Interface: "wg0", Name: "laptop"}
	_, address, err := peer.Check(status)
	if err != nil || address.String() != "10.8.0.3" {
		t.Fatal(address, err)
	}
	for _, bad := range []NewPeer{{Interface: "wg0", Name: "phone"}, {Interface: "wg0", Name: "x", Address: "10.8.0.2"}, {Interface: "wg0", Name: "x", Address: "10.8.0.255"}, {Interface: "office", Name: "x"}, {Interface: "wg0", Name: "a\nb"}} {
		if _, _, err := bad.Check(status); !errors.As(err, &problem) {
			t.Fatalf("%+v accepted", bad)
		}
	}
	if _, err := RemovePeerScript("wg0", "short="); err == nil {
		t.Fatal("bad key accepted")
	}
}

func shell(t *testing.T) string {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	return sh
}

func TestScriptsParse(t *testing.T) {
	sh := shell(t)
	status := ParseStatus(sample)
	create := NewInterface{Name: "wg1", Address: "10.7.0.1/24", Port: 51821, Endpoint: "vpn.example.com:51821", DNS: "1.1.1.1", NAT: true}
	iface, address, _ := (&NewPeer{Interface: "wg0", Name: "x"}).Check(status)
	scripts := []string{StatusScript(), CreateScript(create), AddPeerScript(iface, NewPeer{Interface: "wg0", Name: "it's me", AllTraffic: true}, address)}
	for _, action := range []string{"up", "down", "restart", "delete"} {
		script, err := StateScript("wg0", action)
		if err != nil {
			t.Fatal(err)
		}
		scripts = append(scripts, script)
	}
	remove, _ := RemovePeerScript("wg0", clientKey)
	scripts = append(scripts, remove)
	for _, script := range scripts {
		if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%v %s\n%s", err, output, script)
		}
	}
}

// TestPeerScriptsRun adds and removes a client in a configuration file with
// a stand-in for wg.
func TestPeerScriptsRun(t *testing.T) {
	sh := shell(t)
	dir := t.TempDir()
	posix := filepath.ToSlash(dir)
	if runtime.GOOS == "windows" && len(posix) > 2 && posix[1] == ':' {
		posix = "/" + strings.ToLower(posix[:1]) + posix[2:]
	}
	bin := filepath.Join(dir, "bin")
	_ = os.Mkdir(bin, 0o755)
	fake := "#!/bin/sh\ncase \"$1\" in genkey) echo " + clientKey + ";; pubkey) cat >/dev/null; echo " + serverKey + ";; genpsk) echo " + clientKey + ";; *) exit 1;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "wg"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(bin, "wg-quick"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	conf := filepath.Join(dir, "wg0.conf")
	_ = os.WriteFile(conf, []byte("[Interface]\nAddress = 10.8.0.1/24\nPrivateKey = "+serverKey+"\n\n[Peer]\n# Name = other\nPublicKey = PpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpPpA=\nAllowedIPs = 10.8.0.4/32\n"), 0o600)
	run := func(script string) string {
		script = strings.ReplaceAll(script, "/etc/wireguard/", posix+"/")
		command := exec.Command(sh, "-c", script)
		command.Env = append(os.Environ(), "PATH="+posix+"/bin:"+os.Getenv("PATH"))
		if runtime.GOOS == "windows" {
			command.Env = os.Environ()
			script = "PATH='" + posix + "/bin':$PATH; " + script
			command.Args[2] = script
		}
		output, _ := command.CombinedOutput()
		return string(output)
	}
	iface := Interface{Name: "wg0", Address: "10.8.0.1/24", Endpoint: "1.2.3.4:51820", DNS: "1.1.1.1"}
	address := netip.MustParseAddr("10.8.0.2")
	output := run(AddPeerScript(iface, NewPeer{Interface: "wg0", Name: "it's me"}, address))
	config, ok := ClientConfig(output)
	if !ok || !strings.Contains(config, "Address = 10.8.0.2/32") || !strings.Contains(config, "DNS = 1.1.1.1") || !strings.Contains(config, "Endpoint = 1.2.3.4:51820") || !strings.Contains(config, "AllowedIPs = 10.8.0.0/24") {
		t.Fatal(output)
	}
	written, _ := os.ReadFile(conf)
	if !strings.Contains(string(written), "# Name = it's me\nPublicKey = "+serverKey) {
		t.Fatal(string(written))
	}
	remove, _ := RemovePeerScript("wg0", serverKey)
	if output := run(remove); !strings.Contains(output, "__OK__") {
		t.Fatal(output)
	}
	written, _ = os.ReadFile(conf)
	if strings.Contains(string(written), "it's me") || !strings.Contains(string(written), "# Name = other") || !strings.Contains(string(written), "PrivateKey") {
		t.Fatal(string(written))
	}
}

func TestDualStack(t *testing.T) {
	status := ParseStatus(sample)
	create := NewInterface{Name: "wg1", Address: "10.7.0.1/24 , fd42:7::1/64", Port: 51821, Endpoint: "vpn.example.com:51821", NAT: true}
	if err := create.Check(status); err != nil || create.Address != "10.7.0.1/24, fd42:7::1/64" {
		t.Fatal(create.Address, err)
	}
	if script := CreateScript(create); !strings.Contains(script, "ip6tables -t nat -A POSTROUTING -s fd42:7::/64") || !strings.Contains(script, "net.ipv6.conf.all.forwarding") {
		t.Fatal(script)
	}
	var problem Problem
	for _, bad := range []string{"10.7.0.1/24, 10.9.0.1/24", "10.7.0.1/24, fd42:7::/64", "10.7.0.1/24, fd42:7::1/120"} {
		item := NewInterface{Name: "wg1", Address: bad, Port: 51821, Endpoint: "a.b:1"}
		if err := item.Check(status); !errors.As(err, &problem) {
			t.Fatalf("%s accepted", bad)
		}
	}
	iface := Interface{Name: "wg1", Address: create.Address, Endpoint: "vpn.example.com:51821"}
	v6, ok := PeerV6(iface, netip.MustParseAddr("10.7.0.5"))
	if !ok || v6.String() != "fd42:7::5" {
		t.Fatal(v6, ok)
	}
	if _, ok := PeerV6(Interface{Address: "10.7.0.1/24"}, netip.MustParseAddr("10.7.0.5")); ok {
		t.Fatal("an IPv4-only interface has no IPv6 for peers")
	}
}

func TestDualStackPeerAndAdoptRun(t *testing.T) {
	sh := shell(t)
	dir := t.TempDir()
	posix := filepath.ToSlash(dir)
	if runtime.GOOS == "windows" && len(posix) > 2 && posix[1] == ':' {
		posix = "/" + strings.ToLower(posix[:1]) + posix[2:]
	}
	bin := filepath.Join(dir, "bin")
	_ = os.Mkdir(bin, 0o755)
	fake := "#!/bin/sh\ncase \"$1\" in genkey) echo " + clientKey + ";; pubkey) cat >/dev/null; echo " + serverKey + ";; genpsk) echo " + clientKey + ";; *) exit 1;; esac\n"
	_ = os.WriteFile(filepath.Join(bin, "wg"), []byte(fake), 0o755)
	_ = os.WriteFile(filepath.Join(bin, "wg-quick"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	conf := filepath.Join(dir, "wg0.conf")
	_ = os.WriteFile(conf, []byte("[Interface]\nAddress = 10.8.0.1/24, fd42:8::1/64\nListenPort = 51820\nPrivateKey = "+serverKey+"\n"), 0o600)
	run := func(script string) string {
		script = strings.ReplaceAll(script, "/etc/wireguard/", posix+"/")
		command := exec.Command(sh, "-c", "PATH='"+posix+"/bin':$PATH; "+script)
		output, _ := command.CombinedOutput()
		return string(output)
	}
	adopt, err := AdoptScript("wg0", "vpn.example.com:51820", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	if output := run(adopt); !strings.Contains(output, "__OK__") {
		t.Fatal(output)
	}
	if output := run(adopt); !strings.Contains(output, "__OK__") {
		t.Fatal(output)
	}
	written, _ := os.ReadFile(conf)
	if strings.Count(string(written), "# SP-Endpoint = vpn.example.com:51820") != 1 || !strings.HasPrefix(string(written), "[Interface]\n# SP-Endpoint = vpn.example.com:51820\n# SP-DNS = 1.1.1.1\nAddress") {
		t.Fatalf("%q", written)
	}
	iface := ParseStatus("__CONF__ wg0\n" + strings.ReplaceAll(string(written), "PrivateKey = "+serverKey, "") + "__DUMP__\n").Interfaces[0]
	if iface.Endpoint != "vpn.example.com:51820" {
		t.Fatalf("%+v", iface)
	}
	output := run(AddPeerScript(iface, NewPeer{Interface: "wg0", Name: "phone", AllTraffic: true}, netip.MustParseAddr("10.8.0.2")))
	config, ok := ClientConfig(output)
	if !ok || !strings.Contains(config, "Address = 10.8.0.2/32, fd42:8::2/128") || !strings.Contains(config, "AllowedIPs = 0.0.0.0/0, ::/0") {
		t.Fatal(output)
	}
	if again := run(AddPeerScript(iface, NewPeer{Interface: "wg0", Name: "other"}, netip.MustParseAddr("10.8.0.2"))); !strings.Contains(again, "这个地址已被使用") {
		t.Fatal(again)
	}
	if _, err := AdoptScript("wg0", "not an endpoint", ""); err == nil {
		t.Fatal("bad endpoint accepted")
	}
}
