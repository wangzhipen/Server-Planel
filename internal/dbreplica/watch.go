package dbreplica

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Watch is a replica the panel checks every minute. The login is the saved
// credential of the person who turned it on, resolved at each check, so a
// deleted credential stops the watch instead of keeping a copy.
type Watch struct {
	HostID        string  `json:"hostId"`
	Engine        string  `json:"engine"`
	Port          int     `json:"port"`
	CredentialID  string  `json:"credentialId"`
	OwnerID       string  `json:"ownerId"`
	OwnerRole     string  `json:"ownerRole"`
	MaxLagSeconds float64 `json:"maxLagSeconds"`
}

func (w Watch) key() string { return w.HostID + "|" + w.Engine }

// SettingsStore is where the watch list lives (the panel's settings table).
type SettingsStore interface {
	Get(context.Context, string) (string, bool, error)
	SetMany(context.Context, map[string]string) error
}

const watchKey = "dbreplica.watches"

// Watches keeps the watch list.
type Watches struct {
	Store SettingsStore
	mu    sync.Mutex
}

func (w *Watches) List(ctx context.Context) ([]Watch, error) {
	raw, ok, err := w.Store.Get(ctx, watchKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return []Watch{}, err
	}
	list := []Watch{}
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return []Watch{}, nil
	}
	return list, nil
}

// Find is the watch of a host's database, if any.
func (w *Watches) Find(ctx context.Context, hostID, engine string) (Watch, bool) {
	list, _ := w.List(ctx)
	for _, item := range list {
		if item.HostID == hostID && sameFamily(item.Engine, engine) {
			return item, true
		}
	}
	return Watch{}, false
}

// sameFamily treats MySQL and MariaDB as one: the page may name either.
func sameFamily(a, b string) bool {
	family := func(engine string) string {
		if engine == "mariadb" {
			return "mysql"
		}
		return engine
	}
	return family(a) == family(b)
}

// Set adds or replaces a watch; remove drops it.
func (w *Watches) Set(ctx context.Context, watch Watch, remove bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	list, err := w.List(ctx)
	if err != nil {
		return err
	}
	out := list[:0]
	for _, item := range list {
		if !(item.HostID == watch.HostID && sameFamily(item.Engine, watch.Engine)) {
			out = append(out, item)
		}
	}
	if !remove {
		out = append(out, watch)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	raw, _ := json.Marshal(out)
	return w.Store.SetMany(ctx, map[string]string{watchKey: string(raw)})
}

// Alert is what one check found, for the alert center.
type Alert struct {
	HostID   string
	Key      string
	Level    string
	Text     string
	Resolved bool
}

// AlertKey names the alert of a watch: one per host and database.
func AlertKey(hostID, engine string) string {
	if engine == "mariadb" {
		engine = "mysql"
	}
	return "dbreplica:" + hostID + ":" + engine
}

// Resolve turns a watch into a login; it fails when the credential is gone.
type Resolve func(watch Watch) (Conn, error)

// Check runs every watch once and reports each one's state. A host that
// cannot be reached is not reported: the host-offline alert covers it.
func (s *Service) Check(ctx context.Context, watches []Watch, resolve Resolve) []Alert {
	alerts := []Alert{}
	for _, watch := range watches {
		conn, err := resolve(watch)
		alert := Alert{HostID: watch.HostID, Key: AlertKey(watch.HostID, watch.Engine)}
		if err != nil {
			alert.Level, alert.Text = "warning", "无法检查复制：保存的数据库登录已不可用，请在数据库页重新连接后再开启监控"
			alerts = append(alerts, alert)
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, readTimeout)
		status, err := s.Status(checkCtx, hosts.User{ID: watch.OwnerID, Role: watch.OwnerRole}, watch.HostID, conn)
		cancel()
		switch {
		case err == nil && status.Role != "replica":
			alert.Level, alert.Text = "critical", "这台数据库已经不是从库（复制被解除或配置丢失）"
		case err == nil:
			alert.Level, alert.Text = status.Problem(watch.MaxLagSeconds)
			alert.Resolved = alert.Level == ""
		case isFailed(err):
			alert.Level, alert.Text = "critical", "连不上从库数据库："+err.Error()
		default:
			continue
		}
		alerts = append(alerts, alert)
	}
	return alerts
}

func isFailed(err error) bool {
	return errors.Is(err, ErrFailed)
}

// Watcher checks every watch each interval and hands the results to fire.
func (s *Service) Watcher(ctx context.Context, watches *Watches, resolve Resolve, fire func(Alert), interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if list, err := watches.List(ctx); err == nil && len(list) > 0 {
			for _, alert := range s.Check(ctx, list, resolve) {
				fire(alert)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
