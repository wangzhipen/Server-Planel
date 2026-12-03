package ddns

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
)

func TestNormalize(t *testing.T) {
	for _, bad := range []Entry{
		{Zone: "example.com", Type: "A", Source: SourcePanel},
		{Account: "a", Zone: "example", Type: "A", Source: SourcePanel},
		{Account: "a", Zone: "example.com", Type: "CNAME", Source: SourcePanel},
		{Account: "a", Zone: "example.com", Type: "A", Source: SourceHost},
		{Account: "a", Zone: "example.com", Name: "bad name", Type: "A", Source: SourcePanel},
	} {
		if _, err := Normalize(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v accepted", bad)
		}
	}
	entry, err := Normalize(Entry{Account: "a", Zone: "Example.COM", Type: "aaaa", Source: SourcePanel, HostID: "h", Minutes: 0})
	if err != nil || entry.Name != "@" || entry.Type != "AAAA" || entry.Minutes != 5 || entry.HostID != "" || entry.Zone != "example.com" {
		t.Fatal(entry, err)
	}
}

func TestDue(t *testing.T) {
	now := time.Now()
	entry := Entry{Enabled: true, Minutes: 5}
	if !Due(entry, time.Time{}, now) || Due(entry, now.Add(-time.Minute), now) || !Due(entry, now.Add(-5*time.Minute), now) || Due(Entry{Minutes: 5}, time.Time{}, now) {
		t.Fatal("due")
	}
}

func TestHostScript(t *testing.T) {
	if sh, err := exec.LookPath("sh"); err == nil {
		for _, kind := range []string{"A", "AAAA"} {
			if output, err := exec.Command(sh, "-n", "-c", HostScript(kind)).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, output)
			}
		}
	}
	if ip, err := ParseIP("noise\n__IP__ 203.0.113.9\n", "A"); err != nil || ip != "203.0.113.9" {
		t.Fatal(ip, err)
	}
	for output, kind := range map[string]string{"__NOIP__": "A", "__IP__ 10.0.0.1": "A", "__IP__ 203.0.113.9": "AAAA", "__IP__ <html>": "A"} {
		if _, err := ParseIP(output, kind); err == nil {
			t.Fatalf("%q accepted", output)
		}
	}
}

type fakeRecords struct {
	records []dnsprovider.DNSRecord
	saved   []dnsprovider.DNSRecord
}

func (f *fakeRecords) Records(context.Context, string) ([]dnsprovider.DNSRecord, error) {
	return f.records, nil
}

func (f *fakeRecords) SaveRecord(_ context.Context, _ string, record dnsprovider.DNSRecord) (string, error) {
	f.saved = append(f.saved, record)
	return "new", nil
}

func TestSync(t *testing.T) {
	entry := Entry{Zone: "example.com", Name: "home", Type: "A"}
	fake := &fakeRecords{records: []dnsprovider.DNSRecord{{ID: "1", Name: "home", Type: "A", Value: "203.0.113.1", TTL: 120}, {ID: "2", Name: "www", Type: "A", Value: "203.0.113.1"}}}
	if changed, err := Sync(context.Background(), fake, entry, "203.0.113.1"); changed || err != nil || len(fake.saved) != 0 {
		t.Fatal("an unchanged address is left alone")
	}
	if changed, err := Sync(context.Background(), fake, entry, "203.0.113.2"); !changed || err != nil || fake.saved[0].ID != "1" || fake.saved[0].TTL != 120 || fake.saved[0].Value != "203.0.113.2" {
		t.Fatal(fake.saved, err)
	}
	fake = &fakeRecords{}
	if changed, err := Sync(context.Background(), fake, entry, "203.0.113.2"); !changed || err != nil || fake.saved[0].ID != "" {
		t.Fatal("a missing record is created")
	}
}
