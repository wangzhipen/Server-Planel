package sitessl

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
)

type fakeDNS struct {
	mu      sync.Mutex
	added   []string
	removed []string
	failAdd bool
}

func (f *fakeDNS) AddTXT(_ context.Context, fqdn, value string) (dnsprovider.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAdd {
		return dnsprovider.Record{}, errors.New("quota")
	}
	f.added = append(f.added, fqdn+"="+value)
	return dnsprovider.Record{Zone: "example.com", ID: value, Name: fqdn}, nil
}

func (f *fakeDNS) Remove(_ context.Context, record dnsprovider.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, record.ID)
	return nil
}

func (f *fakeDNS) Zones(context.Context) ([]string, error) { return []string{"example.com"}, nil }

func dnsTestService(t *testing.T, dns *fakeDNS) *Service {
	s := newTestService(t)
	s.Seal = func(value string) (string, error) { return "sealed:" + value, nil }
	s.Open = func(value string) (string, error) { return strings.TrimPrefix(value, "sealed:"), nil }
	s.NewDNS = func(dnsprovider.Credentials) DNSClient { return dns }
	s.WaitDNS = func(context.Context, map[string][]string) error { return nil }
	return s
}

func TestDNSAccounts(t *testing.T) {
	dns := &fakeDNS{}
	s := dnsTestService(t, dns)
	ctx := context.Background()
	if _, _, err := s.AddDNSAccount(ctx, "cf", dnsprovider.Credentials{Kind: dnsprovider.Cloudflare}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing token accepted: %v", err)
	}
	account, zones, err := s.AddDNSAccount(ctx, "主账号", dnsprovider.Credentials{Kind: dnsprovider.Aliyun, ID: "LTAI5tABCDEF", Secret: "very-secret"})
	if err != nil || account.Sealed != "" || account.Hint != "LTAI5t…" || len(zones) != 1 {
		t.Fatalf("add %+v %v %v", account, zones, err)
	}
	listed, _ := s.DNSAccounts(ctx)
	if len(listed) != 1 || listed[0].Sealed != "" {
		t.Fatalf("listed %+v", listed)
	}
	raw, _ := s.Store.Setting(ctx, dnsAccountsKey)
	if !strings.Contains(raw, "sealed:") {
		t.Fatal("credentials not sealed at rest")
	}
	if err := s.RemoveDNSAccount(ctx, account.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveDNSAccount(ctx, account.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove: %v", err)
	}
}

func TestWildcardThroughDNS(t *testing.T) {
	dns := &fakeDNS{}
	s := dnsTestService(t, dns)
	ctx := context.Background()
	account, _, err := s.AddDNSAccount(ctx, "cf", dnsprovider.Credentials{Kind: dnsprovider.Cloudflare, Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{"example.com", "*.example.com"}}, key)
	// The site listens on 8080: DNS-01 does not need port 80.
	site := strings.Replace(enabledSite, "port 80", "port 8080", 1)
	host := &fakeHost{inspect: site, csr: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER}))}
	s.Runner = host.runner(t)
	leafPEM, _, _ := selfSigned(t, []string{"example.com", "*.example.com"}, time.Now().Add(90*24*time.Hour))
	block, _ := pem.Decode([]byte(leafPEM))
	var gotNames []string
	var gotMethod string
	s.ACME = func(ctx context.Context, names []string, csr []byte, method string, publish func(context.Context, []Answer) error) ([][]byte, error) {
		gotNames, gotMethod = names, method
		if err := publish(ctx, []Answer{{Name: "example.com", Token: "t1", Value: "v1"}, {Name: "example.com", Token: "t2", Value: "v2"}}); err != nil {
			return nil, err
		}
		return [][]byte{block.Bytes}, nil
	}
	if _, err := s.Request(ctx, "h1", "example.com", Options{Wildcard: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wildcard without a DNS account: %v", err)
	}
	if _, err := s.Request(ctx, "h1", "example.com", Options{DNSAccount: "dns-missing"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown account: %v", err)
	}
	if _, err := s.Request(ctx, "h1", "example.com", Options{DNSAccount: account.ID, Wildcard: true, AutoRenew: true}); err != nil {
		t.Fatal(err)
	}
	final := waitSettled(t, s, "h1|example.com")
	if final.State != "active" || final.DNSAccount != account.ID || !final.Wildcard || final.LastError != "" {
		t.Fatalf("final %+v", final)
	}
	if gotMethod != "dns-01" || strings.Join(gotNames, ",") != "example.com,www.example.com,*.example.com" {
		t.Fatalf("method %s names %v", gotMethod, gotNames)
	}
	if strings.Join(dns.added, ",") != "_acme-challenge.example.com=v1,_acme-challenge.example.com=v2" || len(dns.removed) != 2 {
		t.Fatalf("added %v removed %v", dns.added, dns.removed)
	}
	if err := s.RemoveDNSAccount(ctx, account.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an account in use was removed: %v", err)
	}
	// Changing the HTTPS options keeps the DNS settings.
	updated, err := s.SetOptions(ctx, "h1|example.com", Options{AutoRenew: true})
	if err != nil || updated.DNSAccount != account.ID || !updated.Wildcard {
		t.Fatalf("options %+v %v", updated, err)
	}
}

func TestDNSFailureCleansUp(t *testing.T) {
	dns := &fakeDNS{}
	s := dnsTestService(t, dns)
	ctx := context.Background()
	account, _, _ := s.AddDNSAccount(ctx, "cf", dnsprovider.Credentials{Kind: dnsprovider.Cloudflare, Token: "tok"})
	s.WaitDNS = func(context.Context, map[string][]string) error { return errors.New("not visible yet") }
	cleanup, err := s.publishDNS(ctx, account.ID, []Answer{{Name: "*.example.com", Value: "v1"}})
	cleanup()
	if err == nil || len(dns.removed) != 1 || dns.added[0] != "_acme-challenge.example.com=v1" {
		t.Fatalf("err %v added %v removed %v", err, dns.added, dns.removed)
	}
}

func TestRegistrable(t *testing.T) {
	for name, want := range map[string]string{"a.b.example.com": "example.com", "example.com": "example.com", "www.example.com.cn": "example.com.cn", "x.co.uk": "x.co.uk"} {
		if got := registrable(name); got != want {
			t.Fatalf("%s = %s", name, got)
		}
	}
}

func TestCopyAndSync(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	host := &fakeHost{inspect: enabledSite}
	pairPEM, pairKey, _ := selfSigned(t, []string{"example.com", "*.example.com"}, time.Now().Add(60*24*time.Hour))
	base := host.runner(t)
	s.Runner = func(ctx context.Context, hostID, command string, timeout time.Duration) (string, int, error) {
		if strings.Contains(decode(t, command), copySplit) {
			return pairPEM + "\n" + copySplit + "\n" + pairKey, 0, nil
		}
		return base(ctx, hostID, command, timeout)
	}
	if _, err := s.Upload(ctx, "h1", "example.com", pairPEM, pairKey, Options{}); err != nil {
		t.Fatal(err)
	}
	results, err := s.Copy(ctx, "h1|example.com", []Target{{HostID: "h2", Domain: "app.example.com"}, {HostID: "h1", Domain: "example.com"}, {HostID: "h3", Domain: "other.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Error != "" || results[0].ID != "h2|app.example.com" || results[1].Error == "" || !strings.Contains(results[2].Error, "other.org") {
		t.Fatalf("results %+v", results)
	}
	source, _ := s.Store.Get(ctx, "h1|example.com")
	copyCert, _ := s.Store.Get(ctx, "h2|app.example.com")
	if strings.Join(source.CopiedTo, ",") != "h2|app.example.com" || copyCert.Source != "copy" || copyCert.CopyOf != source.ID {
		t.Fatalf("source %+v copy %+v", source, copyCert)
	}
	if _, err := s.Renew(ctx, copyCert.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("renewing a copy: %v", err)
	}
	if _, err := s.Copy(ctx, copyCert.ID, []Target{{HostID: "h4", Domain: "x.example.com"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("copying a copy: %v", err)
	}
	// A renewal refreshes the copies.
	installs := strings.Count(strings.Join(host.scripts, "\n"), "__INSTALLED__")
	s.syncCopies(ctx, source)
	if after := strings.Count(strings.Join(host.scripts, "\n"), "__INSTALLED__"); after != installs+1 {
		t.Fatalf("installs %d -> %d", installs, after)
	}
	// Removing the source leaves the copy as a plain upload.
	if err := s.Remove(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	if copyCert, _ = s.Store.Get(ctx, "h2|app.example.com"); copyCert.CopyOf != "" || copyCert.Source != "upload" {
		t.Fatalf("copy after source removal %+v", copyCert)
	}
}
