//go:build windows

package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformState(t *testing.T) {
	cases := []struct {
		whpx bool
		r    labReadiness
		want string
	}{
		{true, labReadiness{}, "on"},
		{false, labReadiness{PlatformPending: true, VirtFirmware: true}, "restart"},
		{false, labReadiness{VirtFirmware: false}, "firmware"},
		// Under a running hypervisor the firmware flag reads false: not a BIOS problem.
		{false, labReadiness{VirtFirmware: false, HypervisorRunning: true, PlatformFeature: "enabled"}, "launchOff"},
		{false, labReadiness{VirtFirmware: true, PlatformFeature: "enabled"}, "launchOff"},
		{false, labReadiness{VirtFirmware: true, PlatformFeature: "disabled"}, "off"},
		{false, labReadiness{VirtFirmware: true}, "unknown"},
	}
	for _, c := range cases {
		if got := platformState(c.whpx, c.r); got != c.want {
			t.Errorf("platformState(%v, %+v) = %s, want %s", c.whpx, c.r, got, c.want)
		}
	}
}

func TestParsePlatformAndVersions(t *testing.T) {
	if feature, hypervisor, err := parsePlatform("1|True\r\n"); err != nil || feature != "enabled" || !hypervisor {
		t.Fatalf("1|True: %s %v %v", feature, hypervisor, err)
	}
	if feature, hypervisor, _ := parsePlatform("2|False"); feature != "disabled" || hypervisor {
		t.Fatalf("2|False: %s %v", feature, hypervisor)
	}
	if _, _, err := parsePlatform("garbage"); err == nil {
		t.Fatal("garbage was read")
	}
	for version, want := range map[string]bool{"15.0.0": true, "15.5.1": false, "17.5": false, "14": true, "x": false} {
		if got := versionBefore(version, 15, 5); got != want {
			t.Errorf("versionBefore(%s) = %v", version, got)
		}
	}
	if !strings.Contains(dismError(0x800F0922).Error(), "(error 0x800F0922)") || !strings.Contains(dismError(0x12345).Error(), "Turn Windows features") {
		t.Fatal(dismError(0x800F0922))
	}
	if got := platformLogValue("\ufeffdism=-2146498529\r\nlaunch=1\r\nDeployment Image", "launch"); got != "1" {
		t.Fatalf("launch = %q", got)
	}
	if script := platformScript(`C:\it's\log.txt`); !strings.Contains(script, `'C:\it''s\log.txt'`) || !strings.Contains(script, "hypervisorlaunchtype auto") {
		t.Fatal(script)
	}
}

func TestDirectAddress(t *testing.T) {
	ip := func(s string) []net.IP { return []net.IP{net.ParseIP(s).To4()} }
	adapters := []labAdapter{
		{"VMware Network Adapter VMnet8", ip("192.168.64.1")},
		{"Meta", ip("198.18.0.1")},
		{"WLAN", ip("172.20.10.3")},
	}
	tun, direct := directAddress(adapters)
	if tun != "Meta" || direct.String() != "172.20.10.3" {
		t.Fatalf("tun %q direct %v", tun, direct)
	}
	// No proxy adapter: nothing to go around.
	if tun, direct := directAddress(adapters[2:]); tun != "" || direct != nil {
		t.Fatalf("without a TUN: %q %v", tun, direct)
	}
	// A TUN recognised by its fake-IP address alone.
	if tun, _ := directAddress([]labAdapter{{"Local Area Connection 3", ip("198.18.0.1")}, {"Ethernet", ip("10.0.0.5")}}); tun != "Local Area Connection 3" {
		t.Fatalf("fake-ip adapter not seen: %q", tun)
	}
	if got := hostOf(labDirectPrefix + "https://mirror.nju.edu.cn/x/y.img"); got != "mirror.nju.edu.cn (direct)" {
		t.Fatal(got)
	}
	if got := plainSource(labDirectPrefix + "https://a/b"); got != "https://a/b" {
		t.Fatal(got)
	}
}

// A mirror that lost the file answers with a web page: it is not saved as
// the image, and it ranks last.
func TestWebPageIsNotTheImage(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=UTF-8")
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte("<html>403 Forbidden</html>"))
	}))
	defer page.Close()
	target := filepath.Join(t.TempDir(), "image.img")
	err := fetchOne(context.Background(), page.URL, strings.Repeat("0", 64), target, nil, false)
	if err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("a web page: %v", err)
	}
	file := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/octet-stream")
		_, _ = writer.Write([]byte(strings.Repeat("x", 4096)))
	}))
	defer file.Close()
	if ordered := rankSources(context.Background(), []string{page.URL, file.URL}); ordered[0] != file.URL {
		t.Fatalf("ranked %v", ordered)
	}
}
