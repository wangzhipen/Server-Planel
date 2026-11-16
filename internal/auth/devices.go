package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"strings"
	"time"
)

// Known devices (account plan A5). A sign-in from a browser type and
// network the account has not used within 90 days counts as a new device,
// and the owner is told by mail. The device is the browser family with its
// system plus the address's /24 (IPv4) or /48 (IPv6), so a changing address
// inside one network or a browser update does not raise a notice.

const KnownDeviceDays = 90

type deviceStore interface {
	// touchDevice remembers a device and reports whether it was new and
	// whether the account had other remembered devices.
	touchDevice(ctx context.Context, userID, key string, now, cutoff time.Time) (isNew, hadOthers bool, err error)
}

// BrowserFamily names a user agent's browser and system, e.g. "Edge/Windows".
func BrowserFamily(userAgent string) string {
	ua := strings.ToLower(userAgent)
	browser := "Other"
	switch {
	case strings.Contains(ua, "serverpanel"):
		browser = "ServerPanel"
	case strings.Contains(ua, "edg/"), strings.Contains(ua, "edga/"), strings.Contains(ua, "edgios/"):
		browser = "Edge"
	case strings.Contains(ua, "opr/"), strings.Contains(ua, "opera"):
		browser = "Opera"
	case strings.Contains(ua, "firefox/"), strings.Contains(ua, "fxios/"):
		browser = "Firefox"
	case strings.Contains(ua, "chrome/"), strings.Contains(ua, "crios/"), strings.Contains(ua, "chromium/"):
		browser = "Chrome"
	case strings.Contains(ua, "safari/"):
		browser = "Safari"
	case strings.Contains(ua, "curl/"), strings.Contains(ua, "python"), strings.Contains(ua, "go-http-client"):
		browser = "Script"
	}
	system := "Other"
	switch {
	case strings.Contains(ua, "android"):
		system = "Android"
	case strings.Contains(ua, "iphone"), strings.Contains(ua, "ipad"), strings.Contains(ua, "ios"):
		system = "iOS"
	case strings.Contains(ua, "windows"):
		system = "Windows"
	case strings.Contains(ua, "mac os"), strings.Contains(ua, "macintosh"):
		system = "macOS"
	case strings.Contains(ua, "cros"):
		system = "ChromeOS"
	case strings.Contains(ua, "linux"):
		system = "Linux"
	}
	return browser + "/" + system
}

// AddressNetwork is the /24 (IPv4) or /48 (IPv6) network of an address, or
// the address itself when it does not parse.
func AddressNetwork(address string) string {
	host := strings.TrimSpace(address)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return host
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.Mask(net.CIDRMask(24, 32)).String() + "/24"
	}
	return ip.Mask(net.CIDRMask(48, 128)).String() + "/48"
}

func deviceKey(userID, userAgent, address string) string {
	sum := sha256.Sum256([]byte("device:" + userID + "|" + BrowserFamily(userAgent) + "|" + AddressNetwork(address)))
	return hex.EncodeToString(sum[:])
}

// RememberDevice records a successful sign-in's device and reports whether
// the owner should be told: the device is new and the account has signed
// in from another device before (a first sign-in is not news). Stores
// without device memory never report one.
func (s *Service) RememberDevice(ctx context.Context, userID, userAgent, address string) bool {
	if s == nil || userID == "" {
		return false
	}
	store, ok := s.store.(deviceStore)
	if !ok {
		return false
	}
	now := s.now().UTC()
	isNew, hadOthers, err := store.touchDevice(ctx, userID, deviceKey(userID, userAgent, address), now, now.Add(-KnownDeviceDays*24*time.Hour))
	return err == nil && isNew && hadOthers
}
