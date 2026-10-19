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
	Hosts           HostReader
	Monitor         Collector
	Store           Store
	Now             func() time.Time
	mu              sync.Mutex
	schedulerCancel context.CancelFunc
	schedulerDone   chan struct{}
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

// StartScheduler runs read-only checks until ctx is cancelled. When hostIDs is
// empty and the HostReader supports AccessibleHosts, the set is refreshed on
// every tick so newly-added or revoked Hosts are reflected without restarting
// the panel. Starting a scheduler replaces the previous one.
func (s *Service) StartScheduler(ctx context.Context, user hosts.User, hostIDs []string, interval time.Duration) {
	if s == nil {
		return
	}
	if interval <= 0 {
		interval = time.Hour
	}
	s.StopScheduler()
	schedulerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.mu.Lock()
	s.schedulerCancel = cancel
	s.schedulerDone = done
	s.mu.Unlock()
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-schedulerCtx.Done():
				return
			case <-ticker.C:
				ids := hostIDs
				if len(ids) == 0 {
					if lister, ok := s.Hosts.(HostLister); ok {
						visible, err := lister.AccessibleHosts(user)
						if err != nil {
							continue
						}
						ids = make([]string, 0, len(visible))
						for _, host := range visible {
							ids = append(ids, host.ID)
						}
					}
				}
				for _, hostID := range ids {
					if schedulerCtx.Err() != nil {
						return
					}
					_, _ = s.Run(schedulerCtx, user, hostID)
				}
			}
		}
	}()
}

// StopScheduler cancels the active scheduled checks. It is safe to call when
// no scheduler is running and is used during controlled shutdown/reload.
func (s *Service) StopScheduler() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.schedulerCancel
	done := s.schedulerDone
	s.schedulerCancel = nil
	s.schedulerDone = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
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
	processStatus := strings.ToLower(strings.TrimSpace(sample.ProcessStatus))
	if processStatus == "" {
		if sample.ProcessCount <= 0 {
			processStatus = string(Critical)
		} else {
			processStatus = string(Normal)
		}
	}
	processItemStatus := healthStatus(processStatus)
	if processItemStatus == Critical {
		check.Status = Critical
		check.Score -= 25
	} else if processItemStatus == Warning && check.Status == Normal {
		check.Status = Warning
		check.Score -= 10
	}
	check.Items = append(check.Items, Item{Metric: "process", Value: processValue, Status: processItemStatus, Message: "collector process check"})
	serviceSignal := strings.ToLower(strings.TrimSpace(sample.ServiceStatus))
	if serviceSignal == "" {
		serviceSignal = strings.ToLower(strings.TrimSpace(sample.ConnectionStatus))
	}
	serviceItemStatus := healthStatus(serviceSignal)
	if serviceSignal == "" {
		// Older direct collectors do not expose a service signal. Their
		// connection succeeded, so retain a normal compatibility result.
		serviceItemStatus = Normal
	}
	if serviceItemStatus == Critical {
		check.Status = Critical
		check.Score -= 25
	} else if serviceItemStatus == Warning && check.Status == Normal {
		check.Status = Warning
		check.Score -= 10
	}
	serviceValue := 1.0
	if serviceItemStatus == Critical {
		serviceValue = 0
	}
	check.Items = append(check.Items, Item{Metric: "service", Value: serviceValue, Status: serviceItemStatus, Message: "collector service/connection check"})
	if len(sample.FailedServices) > 0 {
		check.Score -= 10
		if check.Status == Normal {
			check.Status = Warning
		}
		check.Items = append(check.Items, Item{Metric: "failed_services", Value: float64(len(sample.FailedServices)), Status: Warning, Message: "failed or restart-looping services: " + strings.Join(sample.FailedServices, ", ")})
	}
	if check.Score < 0 {
		check.Score = 0
	}
	return check
}

func healthStatus(value string) Status {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "critical", "offline", "unavailable", "stopped", "failed", "down":
		return Critical
	case "warning", "degraded", "unknown", "pending":
		return Warning
	default:
		return Normal
	}
}
