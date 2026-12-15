// Package ddns keeps a DNS record pointed at the current public IP of a
// host or of the panel: it finds the address, compares it with the record
// at the provider and changes the record when they differ.
package ddns

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
)

var ErrInvalid = errors.New("invalid DDNS entry")

// Problem is a mistake in an entry, said to the operator.
type Problem string

func (p Problem) Error() string { return string(p) }
func (p Problem) Unwrap() error { return ErrInvalid }

// Entry is one name kept up to date.
type Entry struct {
	ID          string `json:"id"`
	Account     string `json:"account"`
	Zone        string `json:"zone"`
	Name        string `json:"name"` // relative to the zone, "@" for the zone
	Type        string `json:"type"` // A or AAAA
	Source      string `json:"source"`
	HostID      string `json:"hostId,omitempty"`
	Minutes     int    `json:"minutes"`
	Enabled     bool   `json:"enabled"`
	LastIP      string `json:"lastIp,omitempty"`
	LastChanged string `json:"lastChanged,omitempty"`
	LastChecked string `json:"lastChecked,omitempty"`
	LastError   string `json:"lastError,omitempty"`
	// Extra are more names in the same zone pointed at the same address,
	// updated together from one lookup ("www", "api", "@"...).
	Extra []string `json:"extra,omitempty"`
	// History is the latest address changes, newest first.
	History []Change `json:"history,omitempty"`
}

// Change is one time the address moved.
type Change struct {
	At   string `json:"at"`
	From string `json:"from,omitempty"`
	To   string `json:"to"`
}

// MaxHistory is how many changes an entry keeps; MaxExtra how many more
// names it may update.
const (
	MaxHistory = 10
	MaxExtra   = 10
)

// Names is the entry's name and its extra names.
func (e Entry) Names() []string {
	return append([]string{e.Name}, e.Extra...)
}

// AddChange records that the address moved from one IP to another.
func (e *Entry) AddChange(from, to string, now time.Time) {
	e.History = append([]Change{{At: now.UTC().Format(time.RFC3339), From: from, To: to}}, e.History...)
	if len(e.History) > MaxHistory {
		e.History = e.History[:MaxHistory]
	}
}

const (
	SourceHost  = "host"
	SourcePanel = "panel"
	MaxEntries  = 50
)

var zoneName = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

// Normalize checks an entry and fills defaults. The status fields are kept
// as they are.
func Normalize(entry Entry) (Entry, error) {
	entry.Zone = strings.ToLower(strings.TrimSpace(entry.Zone))
	entry.Name = strings.TrimSpace(entry.Name)
	if entry.Name == "" {
		entry.Name = "@"
	}
	entry.Type = strings.ToUpper(strings.TrimSpace(entry.Type))
	switch {
	case entry.Account == "":
		return entry, Problem("请选择 DNS 账号")
	case !zoneName.MatchString(entry.Zone):
		return entry, Problem("请选择域名")
	case entry.Type != "A" && entry.Type != "AAAA":
		return entry, Problem("DDNS 只能更新 A 或 AAAA 记录")
	case entry.Source != SourceHost && entry.Source != SourcePanel:
		return entry, Problem("请选择取哪里的 IP")
	case entry.Source == SourceHost && entry.HostID == "":
		return entry, Problem("请选择主机")
	}
	if err := dnsprovider.CheckRecord(dnsprovider.DNSRecord{Name: entry.Name, Type: entry.Type, Value: placeholder(entry.Type)}); err != nil {
		_, reason, _ := strings.Cut(err.Error(), ": ")
		return entry, Problem(reason)
	}
	extra := []string{}
	seen := map[string]bool{strings.ToLower(entry.Name): true}
	for _, name := range entry.Extra {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		if err := dnsprovider.CheckRecord(dnsprovider.DNSRecord{Name: name, Type: entry.Type, Value: placeholder(entry.Type)}); err != nil {
			_, reason, _ := strings.Cut(err.Error(), ": ")
			return entry, Problem(name + "：" + reason)
		}
		seen[strings.ToLower(name)] = true
		extra = append(extra, name)
	}
	if len(extra) > MaxExtra {
		return entry, Problem("一条 DDNS 最多再带 10 个名字")
	}
	entry.Extra = extra
	if entry.Source == SourcePanel {
		entry.HostID = ""
	}
	if entry.Minutes < 1 {
		entry.Minutes = 5
	}
	if entry.Minutes > 1440 {
		entry.Minutes = 1440
	}
	return entry, nil
}

func placeholder(kind string) string {
	if kind == "AAAA" {
		return "2001:db8::1"
	}
	return "192.0.2.1"
}

// Due says whether an entry should be checked now.
func Due(entry Entry, last time.Time, now time.Time) bool {
	return entry.Enabled && (last.IsZero() || now.Sub(last) >= time.Duration(entry.Minutes)*time.Minute-10*time.Second)
}

// lookups answer with the caller's address as plain text. The first is
// reachable from mainland China; the others from everywhere else.
var lookups = map[string][]string{
	"A":    {"https://4.ipw.cn", "https://api.ipify.org", "https://ipv4.icanhazip.com"},
	"AAAA": {"https://6.ipw.cn", "https://api6.ipify.org", "https://ipv6.icanhazip.com"},
}

// HostScript prints the host's public address of the type.
func HostScript(kind string) string {
	flag := "-4"
	if kind == "AAAA" {
		flag = "-6"
	}
	return "for u in " + strings.Join(lookups[kind], " ") + "; do r=$(curl " + flag + " -fsS --max-time 8 \"$u\" 2>/dev/null || wget " + flag + " -qO- -T 8 \"$u\" 2>/dev/null); r=$(printf '%s' \"$r\" | tr -d ' \\r\\n'); [ -n \"$r\" ] && { echo \"__IP__ $r\"; exit 0; }; done; echo __NOIP__"
}

// ParseIP reads HostScript's output.
func ParseIP(output, kind string) (string, error) {
	for _, line := range strings.Split(output, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "__IP__ "); ok {
			return checkIP(value, kind)
		}
	}
	return "", errors.New("没能取得公网 IP（主机无法访问 IP 查询服务，或者没有这种地址）")
}

func checkIP(value, kind string) (string, error) {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil || (kind == "A") != (ip.To4() != nil) {
		return "", fmt.Errorf("IP 查询服务返回了无效地址：%.60s", value)
	}
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return "", fmt.Errorf("取得的不是公网地址：%s", ip)
	}
	return ip.String(), nil
}

// PanelIP finds the panel's own public address of the type.
func PanelIP(ctx context.Context, kind string) (string, error) {
	network := "tcp4"
	if kind == "AAAA" {
		network = "tcp6"
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, address)
	}}}
	var last error
	for _, address := range lookups[kind] {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return "", err
		}
		response, err := client.Do(request)
		if err != nil {
			last = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(response.Body, 256))
		response.Body.Close()
		if response.StatusCode == http.StatusOK {
			return checkIP(string(body), kind)
		}
		last = fmt.Errorf("%s: HTTP %d", address, response.StatusCode)
	}
	return "", fmt.Errorf("没能取得面板的公网 IP：%v", last)
}

// Records is what Sync needs from a provider account.
type Records interface {
	Records(ctx context.Context, zone string) ([]dnsprovider.DNSRecord, error)
	SaveRecord(ctx context.Context, zone string, record dnsprovider.DNSRecord) (string, error)
}

// Sync points the entry's records (its name and extra names) at ip, reading
// the zone once. It reports whether it changed anything; a missing record
// is created. Every name is tried; the first failure is returned.
func Sync(ctx context.Context, client Records, entry Entry, ip string) (bool, error) {
	records, err := client.Records(ctx, entry.Zone)
	if err != nil {
		return false, err
	}
	changed := false
	var first error
	for _, name := range entry.Names() {
		did, err := syncName(ctx, client, records, entry, name, ip)
		changed = changed || did
		if err != nil && first == nil {
			first = fmt.Errorf("%s: %w", name, err)
		}
	}
	return changed, first
}

func syncName(ctx context.Context, client Records, records []dnsprovider.DNSRecord, entry Entry, name, ip string) (bool, error) {
	var found *dnsprovider.DNSRecord
	for index := range records {
		record := records[index]
		if strings.EqualFold(record.Name, name) && strings.EqualFold(record.Type, entry.Type) {
			if record.Value == ip {
				return false, nil
			}
			if found == nil {
				found = &records[index]
			}
		}
	}
	record := dnsprovider.DNSRecord{Name: name, Type: entry.Type, Value: ip, TTL: 600}
	if found != nil {
		record.ID, record.TTL, record.Proxied = found.ID, found.TTL, found.Proxied
	}
	_, err := client.SaveRecord(ctx, entry.Zone, record)
	return err == nil, err
}
