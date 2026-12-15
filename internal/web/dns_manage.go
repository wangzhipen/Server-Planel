package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/ddns"
	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/sitessl"
	"github.com/gin-gonic/gin"
)

const ddnsKey = "dns.ddns"

var ddnsUser = hosts.User{ID: "ddns", Role: "admin"}

// dnsManager edits the records of the stored DNS provider accounts and keeps
// DDNS entries up to date.
type dnsManager struct {
	accounts *sitessl.Service
	settings interface {
		GetJSON(context.Context, string, any) (bool, error)
		SetJSON(context.Context, string, any) error
	}
	exec  func(context.Context, hosts.User, string, string, time.Duration) (hostexec.Result, error)
	audit *audit.Service

	saving  sync.Mutex
	mu      sync.Mutex
	checked map[string]time.Time
	// panelIP finds the panel's address; replaceable in tests.
	panelIP func(context.Context, string) (string, error)
}

func dnsError(err error) error {
	if errors.Is(err, dnsprovider.ErrInvalid) || errors.Is(err, sitessl.ErrInvalid) {
		_, reason, found := strings.Cut(err.Error(), ": ")
		if !found {
			reason = err.Error()
		}
		return userProblem(reason)
	}
	if errors.Is(err, ddns.ErrInvalid) {
		return userProblem(err.Error())
	}
	return err
}

func registerDNSRoutes(group *gin.RouterGroup, m *dnsManager) {
	group.POST(generated.GinPath("dns.records"), m.records)
	group.POST(generated.GinPath("dns.ddns"), m.ddnsRoute)
}

func (m *dnsManager) records(c *gin.Context) {
	var input struct {
		Action  string                `json:"action"`
		Account string                `json:"account"`
		Zone    string                `json:"zone"`
		ID      string                `json:"id"`
		Record  dnsprovider.DNSRecord `json:"record"`
	}
	principal, ok := adminInput(c, m != nil && m.accounts != nil, &input)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
	defer cancel()
	client, err := m.accounts.DNSRecordClient(ctx, input.Account)
	if err != nil {
		answer(c, nil, dnsError(err))
		return
	}
	out := gin.H{}
	switch input.Action {
	case "zones":
		var zones []string
		zones, err = client.Zones(ctx)
		out["zones"] = zones
	case "list":
		var records []dnsprovider.DNSRecord
		records, err = client.Records(ctx, input.Zone)
		out["records"] = records
	case "save":
		var id string
		id, err = client.SaveRecord(ctx, input.Zone, input.Record)
		out["id"] = id
		recordAdmin(c, m.audit, principal, "dns.record.save", "", input.Record.Name+"."+input.Zone+" "+input.Record.Type+" "+input.Record.Value, dnsError(err))
	case "delete":
		err = client.DeleteRecord(ctx, input.Zone, input.ID)
		recordAdmin(c, m.audit, principal, "dns.record.delete", "", input.Record.Name+"."+input.Zone+" "+input.Record.Type, dnsError(err))
	default:
		err = userProblem("invalid action")
	}
	answer(c, out, dnsError(err))
}

func (m *dnsManager) list(ctx context.Context) ([]ddns.Entry, error) {
	items := []ddns.Entry{}
	_, err := m.settings.GetJSON(ctx, ddnsKey, &items)
	if items == nil {
		items = []ddns.Entry{}
	}
	return items, err
}

func (m *dnsManager) ddnsRoute(c *gin.Context) {
	var input struct {
		Action string     `json:"action"`
		ID     string     `json:"id"`
		Entry  ddns.Entry `json:"entry"`
	}
	principal, ok := adminInput(c, m != nil && m.settings != nil, &input)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var items []ddns.Entry
	var err error
	switch input.Action {
	case "list":
		items, err = m.list(ctx)
	case "save":
		items, err = m.save(ctx, input.Entry)
		recordAdmin(c, m.audit, principal, "dns.ddns.save", input.Entry.HostID, input.Entry.Name+"."+input.Entry.Zone, dnsError(err))
	case "delete":
		items, err = m.remove(ctx, input.ID)
		recordAdmin(c, m.audit, principal, "dns.ddns.delete", "", input.ID, dnsError(err))
	case "run":
		runCtx, cancel := context.WithTimeout(ctx, time.Minute)
		err = m.runOne(runCtx, input.ID)
		cancel()
		if err == nil {
			items, err = m.list(ctx)
		}
	default:
		err = userProblem("invalid action")
	}
	answer(c, gin.H{"entries": items}, dnsError(err))
}

func (m *dnsManager) save(ctx context.Context, entry ddns.Entry) ([]ddns.Entry, error) {
	m.saving.Lock()
	defer m.saving.Unlock()
	entry, err := ddns.Normalize(entry)
	if err != nil {
		return nil, err
	}
	if _, err := m.accounts.DNSRecordClient(ctx, entry.Account); err != nil {
		return nil, err
	}
	items, err := m.list(ctx)
	if err != nil {
		return nil, err
	}
	at := -1
	for index, item := range items {
		if entry.ID != "" && item.ID == entry.ID {
			at = index
		} else if item.Zone == entry.Zone && item.Type == entry.Type && sharesName(item, entry) {
			return nil, userProblem("这个域名已经有 DDNS 了")
		}
	}
	if at >= 0 {
		old := items[at]
		entry.LastIP, entry.LastChanged, entry.LastChecked, entry.LastError, entry.History = old.LastIP, old.LastChanged, old.LastChecked, old.LastError, old.History
		items[at] = entry
	} else {
		if len(items) >= ddns.MaxEntries {
			return nil, userProblem("最多 50 条 DDNS")
		}
		raw := make([]byte, 8)
		_, _ = rand.Read(raw)
		entry.ID = hex.EncodeToString(raw)
		items = append(items, entry)
	}
	m.mu.Lock()
	delete(m.checked, entry.ID)
	m.mu.Unlock()
	return items, m.settings.SetJSON(ctx, ddnsKey, items)
}

func (m *dnsManager) remove(ctx context.Context, id string) ([]ddns.Entry, error) {
	m.saving.Lock()
	defer m.saving.Unlock()
	items, err := m.list(ctx)
	if err != nil {
		return nil, err
	}
	kept := []ddns.Entry{}
	for _, item := range items {
		if item.ID != id {
			kept = append(kept, item)
		}
	}
	if len(kept) == len(items) {
		return nil, userProblem("DDNS 记录不存在")
	}
	return kept, m.settings.SetJSON(ctx, ddnsKey, kept)
}

func (m *dnsManager) run(stop <-chan struct{}) {
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		m.tick(ctx, time.Now())
		cancel()
		timer.Reset(time.Minute)
	}
}

func (m *dnsManager) tick(ctx context.Context, now time.Time) {
	items, err := m.list(ctx)
	if err != nil {
		return
	}
	for _, item := range items {
		m.mu.Lock()
		last := m.checked[item.ID]
		m.mu.Unlock()
		if !ddns.Due(item, last, now) {
			continue
		}
		if err := m.runOne(ctx, item.ID); err != nil {
			log.Printf("ddns: %s.%s: %v", item.Name, item.Zone, err)
		}
	}
}

// runOne checks one entry now and records the outcome on it.
func (m *dnsManager) runOne(ctx context.Context, id string) error {
	items, err := m.list(ctx)
	if err != nil {
		return err
	}
	var entry *ddns.Entry
	for index := range items {
		if items[index].ID == id {
			entry = &items[index]
		}
	}
	if entry == nil {
		return userProblem("DDNS 记录不存在")
	}
	m.mu.Lock()
	if m.checked == nil {
		m.checked = map[string]time.Time{}
	}
	m.checked[id] = time.Now()
	m.mu.Unlock()
	ip, changed, problem := m.sync(ctx, *entry)
	now := time.Now().UTC().Format(time.RFC3339)
	update := func(item *ddns.Entry) {
		item.LastChecked, item.LastError = now, ""
		if problem != nil {
			item.LastError = problem.Error()
		}
		if ip != "" {
			item.LastIP = ip
		}
		if changed {
			item.LastChanged = now
			item.AddChange(entry.LastIP, ip, time.Now())
		}
	}
	m.saving.Lock()
	defer m.saving.Unlock()
	fresh, err := m.list(ctx)
	if err != nil {
		return err
	}
	for index := range fresh {
		if fresh[index].ID == id {
			update(&fresh[index])
		}
	}
	if err := m.settings.SetJSON(ctx, ddnsKey, fresh); err != nil {
		return err
	}
	if changed && m.audit != nil {
		audit.RecordBestEffort(ctx, m.audit, audit.Event{UserID: ddnsUser.ID, Username: "ddns", Role: "system", Action: "dns.ddns.update", HostID: entry.HostID, Target: strings.Join(entry.Names(), ",") + "." + entry.Zone + " → " + ip, Outcome: "success"})
	}
	return nil
}

// sharesName says whether two entries update a name in common.
func sharesName(a, b ddns.Entry) bool {
	for _, left := range a.Names() {
		for _, right := range b.Names() {
			if strings.EqualFold(left, right) {
				return true
			}
		}
	}
	return false
}

func (m *dnsManager) sync(ctx context.Context, entry ddns.Entry) (ip string, changed bool, err error) {
	if entry.Source == ddns.SourcePanel {
		find := m.panelIP
		if find == nil {
			find = ddns.PanelIP
		}
		ip, err = find(ctx, entry.Type)
	} else {
		if m.exec == nil {
			return "", false, errors.New("主机命令通道不可用")
		}
		var result hostexec.Result
		result, err = m.exec(ctx, ddnsUser, entry.HostID, ddns.HostScript(entry.Type), 45*time.Second)
		if err == nil {
			ip, err = ddns.ParseIP(result.Output, entry.Type)
		}
	}
	if err != nil {
		return "", false, err
	}
	client, err := m.accounts.DNSRecordClient(ctx, entry.Account)
	if err != nil {
		return ip, false, err
	}
	changed, err = ddns.Sync(ctx, client, entry, ip)
	return ip, changed, err
}
