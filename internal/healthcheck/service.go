package healthcheck

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/google/uuid"
)

var (
	ErrUnavailable = errors.New("health check is unavailable")
	ErrDenied      = errors.New("health check host access denied")
)

type HostReader interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}
type HostLister interface {
	AccessibleHosts(hosts.User) ([]hosts.Host, error)
}
type Collector interface {
	Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
}
type Store interface {
	Create(context.Context, Check) error
	Get(context.Context, string) (Check, error)
	List(context.Context, string, string, int) ([]Check, error)
}
type scopedStore interface {
	ListByHosts(context.Context, string, []string, int) ([]Check, error)
}

type Service struct {
	Hosts   HostReader
	Monitor Collector
	Store   Store
	Now     func() time.Time
	mu      sync.Mutex
}

func NewService(hosts HostReader, monitor Collector, store Store) *Service {
	return &Service{Hosts: hosts, Monitor: monitor, Store: store, Now: time.Now}
}

func (s *Service) Run(ctx context.Context, user hosts.User, hostID string) (Check, error) {
	if s == nil || s.Hosts == nil || s.Monitor == nil || s.Store == nil {
		return Check{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Check{}, ErrDenied
	}
	sample, err := s.Monitor.Collect(ctx, user, host.ID)
	if err != nil {
		return Check{}, err
	}
	check := evaluate(user.ID, host.ID, sample, s.now())
	if err := s.Store.Create(ctx, check); err != nil {
		return Check{}, err
	}
	return check, nil
}

func (s *Service) Get(ctx context.Context, user hosts.User, id string) (Check, error) {
	if s == nil || s.Store == nil {
		return Check{}, ErrUnavailable
	}
	check, err := s.Store.Get(ctx, id)
	if err != nil {
		return Check{}, err
	}
	if user.Role != "admin" && check.UserID != user.ID {
		return Check{}, ErrDenied
	}
	if s.Hosts != nil {
		if _, err := s.Hosts.AuthorizeHost(user, check.HostID); err != nil {
			return Check{}, ErrDenied
		}
	}
	return check, nil
}

func (s *Service) List(ctx context.Context, user hosts.User, hostID string, limit int) ([]Check, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	if hostID != "" && s.Hosts != nil {
		if _, err := s.Hosts.AuthorizeHost(user, hostID); err != nil {
			return nil, ErrDenied
		}
	}
	userID := ""
	if user.Role != "admin" {
		userID = user.ID
		if hostID == "" {
			if lister, ok := s.Hosts.(HostLister); ok {
				visible, err := lister.AccessibleHosts(user)
				if err != nil {
					return nil, ErrDenied
				}
				ids := make([]string, 0, len(visible))
				for _, host := range visible {
					ids = append(ids, host.ID)
				}
				if scoped, ok := s.Store.(scopedStore); ok {
					return scoped.ListByHosts(ctx, userID, ids, limit)
				}
			}
		}
	}
	return s.Store.List(ctx, userID, hostID, limit)
}

// StartScheduler runs read-only checks for the supplied hosts until ctx is
// cancelled. Callers choose the interval and host list, making scheduling
// explicit and easy to disable in constrained environments.
func (s *Service) StartScheduler(ctx context.Context, user hosts.User, hostIDs []string, interval time.Duration) {
	if interval <= 0 {
		interval = time.Hour
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for _, hostID := range hostIDs {
					_, _ = s.Run(ctx, user, hostID)
				}
			}
		}
	}()
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func evaluate(userID, hostID string, sample monitoring.Sample, now time.Time) Check {
	check := Check{ID: uuid.NewString(), UserID: userID, HostID: hostID, Score: 100, Status: Normal, CreatedAt: now.UTC()}
	add := func(metric string, value float64, warn, critical float64, message string) {
		status := Normal
		if value >= critical {
			status = Critical
			check.Score -= 25
		} else if value >= warn {
			status = Warning
			check.Score -= 10
		}
		check.Items = append(check.Items, Item{Metric: metric, Value: value, Status: status, Message: message})
		if status == Critical {
			check.Status = Critical
		} else if status == Warning && check.Status == Normal {
			check.Status = Warning
		}
	}
	add("cpu", sample.CPU.Usage, 75, 90, "CPU usage")
	add("memory", sample.Memory.Usage, 75, 90, "memory usage")
	maxDisk := 0.0
	for _, disk := range sample.Disk {
		if disk.Usage > maxDisk {
			maxDisk = disk.Usage
		}
	}
	add("disk", maxDisk, 80, 95, "highest disk usage")
	cores := sample.CPU.Cores
	if cores < 1 {
		cores = 1
	}
	loadPerCore := sample.Load.One / float64(cores)
	add("load", loadPerCore, 1.0, 2.0, "one-minute load per CPU core")
	networkRate := 0.0
	networkIssues := 0.0
	for _, nic := range sample.Network {
		networkRate += nic.ReceiveRateBytes + nic.TransmitRateBytes
		networkIssues += float64(nic.ReceiveErrors + nic.TransmitErrors + nic.ReceiveDrops + nic.TransmitDrops)
	}
	networkStatus := Normal
	if networkIssues >= 10 {
		networkStatus = Critical
		check.Score -= 25
		check.Status = Critical
	} else if networkIssues > 0 {
		networkStatus = Warning
		check.Score -= 10
		if check.Status == Normal {
			check.Status = Warning
		}
	}
	check.Items = append(check.Items, Item{Metric: "network", Value: networkRate, Status: networkStatus, Message: "network throughput and error sample collected"})
	processValue := float64(sample.ProcessCount)
	processStatus := Normal
	if sample.ProcessCount <= 0 {
		processStatus, check.Status, check.Score = Critical, Critical, check.Score-25
	}
	check.Items = append(check.Items, Item{Metric: "process", Value: processValue, Status: processStatus, Message: "running process count"})
	serviceStatus := Normal
	if strings.EqualFold(sample.ConnectionStatus, "offline") || strings.EqualFold(sample.ConnectionStatus, "unavailable") {
		serviceStatus = Critical
		check.Status = Critical
		check.Score -= 25
	}
	check.Items = append(check.Items, Item{Metric: "service", Value: 1, Status: serviceStatus, Message: "monitoring connection status"})
	if check.Score < 0 {
		check.Score = 0
	}
	return check
}
