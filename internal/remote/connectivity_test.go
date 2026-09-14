package remote

import (
	"context"
	"net/netip"
	"testing"
)

func TestTargetPolicyBlocksMetadataAndPrivateRebinding(t *testing.T) {
	policy := DefaultTargetPolicy()
	if _, err := policy.ValidateTarget(context.Background(), "169.254.169.254:80"); err == nil || NetworkCode(err) != ACLDenied {
		t.Fatalf("metadata error code = %s, err=%v", NetworkCode(err), err)
	}
	if _, err := policy.ValidateTarget(context.Background(), "10.0.0.2:80"); NetworkCode(err) != ACLDenied {
		t.Fatalf("private target error code = %s, err=%v", NetworkCode(err), err)
	}
	policy.AllowedCIDRs = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	policy.AllowedPorts = []PortRange{{Min: 443, Max: 443}}
	policy.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.0.2.8")}, nil
	}
	target, err := policy.ValidateTarget(context.Background(), "service.example:443")
	if err != nil || target.Address != netip.MustParseAddr("192.0.2.8") {
		t.Fatalf("allowlisted target = %+v, err=%v", target, err)
	}
	policy.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.4")}, nil
	}
	if err := policy.Revalidate(context.Background(), target); NetworkCode(err) != ACLDenied {
		t.Fatalf("rebinding error code = %s, err=%v", NetworkCode(err), err)
	}
}

func TestTargetPolicyBlocksMappedIPv6AndPortEscape(t *testing.T) {
	policy := DefaultTargetPolicy()
	policy.AllowedCIDRs = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	policy.AllowedPorts = []PortRange{{Min: 443, Max: 443}}
	if _, err := policy.ValidateTarget(context.Background(), "[::ffff:10.0.0.1]:443"); NetworkCode(err) != ACLDenied {
		t.Fatalf("mapped private target error code = %s, err=%v", NetworkCode(err), err)
	}
	if _, err := policy.ValidateTarget(context.Background(), "192.0.2.1:22"); NetworkCode(err) != ACLDenied {
		t.Fatalf("port escape error code = %s, err=%v", NetworkCode(err), err)
	}
	policy.AllowedCIDRs = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	policy.AllowedPorts = []PortRange{{Min: 22, Max: 22}}
	if _, err := policy.ValidateTarget(context.Background(), "10.0.0.2:22"); err != nil {
		t.Fatalf("explicit private CIDR should be allowed: %v", err)
	}
}

func TestTargetPolicyRequiresExplicitMetadataOptIn(t *testing.T) {
	policy := DefaultTargetPolicy()
	policy.AllowMetadata = true
	policy.AllowedCIDRs = []netip.Prefix{netip.MustParsePrefix("169.254.169.254/32")}
	if _, err := policy.ValidateTarget(context.Background(), "169.254.169.254:80"); err != nil {
		t.Fatalf("explicit metadata policy rejected: %v", err)
	}
}

func TestTargetPolicyPrivateOptIn(t *testing.T) {
	policy := DefaultTargetPolicy()
	policy.AllowPrivate = true
	if _, err := policy.ValidateTarget(context.Background(), "10.0.0.2:22"); err != nil {
		t.Fatalf("private opt-in rejected: %v", err)
	}
}

func TestProxyAndRelayPoliciesNeverDisableTLS(t *testing.T) {
	if _, err := NewHTTPTransport(ProxyConfig{URL: "ftp://proxy.example"}); err == nil {
		t.Fatal("unsupported proxy scheme accepted")
	}
	if _, err := NewHTTPTransport(ProxyConfig{URL: "https://user:secret@proxy.example"}); err == nil {
		t.Fatal("proxy credentials embedded in URL accepted")
	}
	transport, err := NewHTTPTransport(ProxyConfig{URL: "https://proxy.example", NoProxy: []string{"localhost"}})
	if err != nil || transport.TLSClientConfig == nil || transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("transport weakened TLS: %#v, err=%v", transport.TLSClientConfig, err)
	}
	if _, err := ValidateRelayEndpoint("http://relay.example"); NetworkCode(err) != RelayUnavailable {
		t.Fatalf("relay endpoint error code = %s, err=%v", NetworkCode(err), err)
	}
	if _, err := ValidateRelayEndpoint("wss://relay.example:8443"); NetworkCode(err) != RelayUnavailable {
		t.Fatalf("relay port error code = %s, err=%v", NetworkCode(err), err)
	}
}
