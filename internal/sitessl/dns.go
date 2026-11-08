package sitessl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
)

// DNS accounts let the panel answer ACME DNS-01 challenges through a DNS
// provider's API, which works for wildcard names and for sites that do not
// listen on port 80. Credentials are sealed at rest and never sent back.

const dnsAccountsKey = "dns.accounts"

var accountName = regexp.MustCompile(`^[\p{L}\p{N} ._-]{1,40}$`)

// DNSAccount is one provider account.
type DNSAccount struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Hint      string `json:"hint"` // the start of the key ID, to tell accounts apart
	Sealed    string `json:"sealed,omitempty"`
	CreatedAt string `json:"createdAt"`
}

// DNSClient is what issuance needs from a provider.
type DNSClient interface {
	AddTXT(ctx context.Context, fqdn, value string) (dnsprovider.Record, error)
	Remove(ctx context.Context, record dnsprovider.Record) error
	Zones(ctx context.Context) ([]string, error)
}

func (s *Service) dnsAccounts(ctx context.Context) ([]DNSAccount, error) {
	raw, err := s.Store.Setting(ctx, dnsAccountsKey)
	accounts := []DNSAccount{}
	if err != nil || raw == "" {
		return accounts, err
	}
	err = json.Unmarshal([]byte(raw), &accounts)
	return accounts, err
}

func (s *Service) saveDNSAccounts(ctx context.Context, accounts []DNSAccount) error {
	data, err := json.Marshal(accounts)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, dnsAccountsKey, string(data))
}

// DNSAccounts lists the accounts without their credentials.
func (s *Service) DNSAccounts(ctx context.Context) ([]DNSAccount, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	accounts, err := s.dnsAccounts(ctx)
	for index := range accounts {
		accounts[index].Sealed = ""
	}
	return accounts, err
}

func hint(credentials dnsprovider.Credentials) string {
	value := strings.TrimSpace(credentials.ID)
	if value == "" {
		value = strings.TrimSpace(credentials.Token)
	}
	if len(value) > 6 {
		value = value[:6]
	}
	return value + "…"
}

// AddDNSAccount checks the credentials against the provider, then stores
// them. It returns the zones the account can manage.
func (s *Service) AddDNSAccount(ctx context.Context, name string, credentials dnsprovider.Credentials) (DNSAccount, []string, error) {
	if s == nil || s.Store == nil {
		return DNSAccount{}, nil, ErrUnavailable
	}
	name = strings.TrimSpace(name)
	if !accountName.MatchString(name) {
		return DNSAccount{}, nil, invalid("账号名称需为 1–40 个字符")
	}
	if err := credentials.Check(); err != nil {
		_, reason, _ := strings.Cut(err.Error(), ": ")
		return DNSAccount{}, nil, invalid("%s", reason)
	}
	if s.Seal == nil {
		return DNSAccount{}, nil, ErrUnavailable
	}
	zones, err := s.dnsClient(credentials).Zones(ctx)
	if err != nil {
		return DNSAccount{}, nil, invalid("无法用这组凭据访问 DNS 服务商：%s", err.Error())
	}
	raw, _ := json.Marshal(credentials)
	sealed, err := s.Seal(string(raw))
	if err != nil {
		return DNSAccount{}, nil, err
	}
	buffer := make([]byte, 6)
	_, _ = rand.Read(buffer)
	account := DNSAccount{ID: "dns-" + hex.EncodeToString(buffer), Name: name, Kind: credentials.Kind, Hint: hint(credentials), Sealed: sealed, CreatedAt: stamp(s.now())}
	accounts, err := s.dnsAccounts(ctx)
	if err != nil {
		return DNSAccount{}, nil, err
	}
	if err := s.saveDNSAccounts(ctx, append(accounts, account)); err != nil {
		return DNSAccount{}, nil, err
	}
	account.Sealed = ""
	sort.Strings(zones)
	return account, zones, nil
}

// RemoveDNSAccount forgets an account no certificate still renews with.
func (s *Service) RemoveDNSAccount(ctx context.Context, id string) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	certs, err := s.Store.All(ctx)
	if err != nil {
		return err
	}
	for _, cert := range certs {
		if cert.DNSAccount == id {
			return invalid("证书 %s 还在用这个账号续期，请先改用其他方式", cert.Domain)
		}
	}
	accounts, err := s.dnsAccounts(ctx)
	if err != nil {
		return err
	}
	kept := []DNSAccount{}
	for _, account := range accounts {
		if account.ID != id {
			kept = append(kept, account)
		}
	}
	if len(kept) == len(accounts) {
		return ErrNotFound
	}
	return s.saveDNSAccounts(ctx, kept)
}

// DNSZones lists the zones an account manages now.
func (s *Service) DNSZones(ctx context.Context, id string) ([]string, error) {
	client, err := s.accountClient(ctx, id)
	if err != nil {
		return nil, err
	}
	zones, err := client.Zones(ctx)
	sort.Strings(zones)
	return zones, err
}

func (s *Service) dnsClient(credentials dnsprovider.Credentials) DNSClient {
	if s.NewDNS != nil {
		return s.NewDNS(credentials)
	}
	return dnsprovider.New(credentials)
}

func (s *Service) accountClient(ctx context.Context, id string) (DNSClient, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	accounts, err := s.dnsAccounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, account := range accounts {
		if account.ID != id {
			continue
		}
		if s.Open == nil {
			return nil, ErrUnavailable
		}
		raw, err := s.Open(account.Sealed)
		if err != nil {
			return nil, errors.New("DNS 账号凭据无法解密")
		}
		var credentials dnsprovider.Credentials
		if err := json.Unmarshal([]byte(raw), &credentials); err != nil {
			return nil, errors.New("DNS 账号凭据无法解密")
		}
		return s.dnsClient(credentials), nil
	}
	return nil, invalid("DNS 账号不存在，请重新选择")
}

// challengeName is where the TXT record for a name goes; a wildcard and
// its base name share one.
func challengeName(name string) string {
	return "_acme-challenge." + strings.TrimPrefix(name, "*.")
}

// publishDNS creates the TXT records, waits until the zone's nameservers
// serve them and returns a function that removes them.
func (s *Service) publishDNS(ctx context.Context, account string, answers []Answer) (func(), error) {
	client, err := s.accountClient(ctx, account)
	if err != nil {
		return func() {}, err
	}
	created := []dnsprovider.Record{}
	cleanup := func() {
		removeCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, record := range created {
			if err := client.Remove(removeCtx, record); err != nil {
				log.Printf("site ssl: remove TXT %s: %v", record.Name, err)
			}
		}
	}
	want := map[string][]string{}
	for _, answer := range answers {
		fqdn := challengeName(answer.Name)
		record, err := client.AddTXT(ctx, fqdn, answer.Value)
		if err != nil {
			cleanup()
			return func() {}, fmt.Errorf("添加 TXT 记录 %s 失败：%w", fqdn, err)
		}
		created = append(created, record)
		want[fqdn] = append(want[fqdn], answer.Value)
	}
	wait := s.WaitDNS
	if wait == nil {
		wait = func(ctx context.Context, want map[string][]string) error {
			servers := dnsprovider.Resolvers
			for name := range want {
				servers = dnsprovider.Nameservers(ctx, registrable(strings.TrimPrefix(name, "_acme-challenge.")))
				break
			}
			return dnsprovider.Wait(ctx, servers, want, 3*time.Minute, 10*time.Second, nil)
		}
	}
	if err := wait(ctx, want); err != nil {
		cleanup()
		return func() {}, err
	}
	return cleanup, nil
}

// registrable is a rough guess at the zone apex for a nameserver lookup:
// the last two labels, or three under common second-level suffixes.
func registrable(name string) string {
	labels := strings.Split(strings.TrimSuffix(name, "."), ".")
	if len(labels) <= 2 {
		return name
	}
	keep := 2
	switch labels[len(labels)-2] {
	case "com", "net", "org", "gov", "edu", "co", "ac":
		if len(labels[len(labels)-1]) == 2 {
			keep = 3
		}
	}
	if len(labels) < keep {
		keep = len(labels)
	}
	return strings.Join(labels[len(labels)-keep:], ".")
}
