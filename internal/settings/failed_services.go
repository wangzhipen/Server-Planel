package settings

import (
	"context"
	"fmt"
	"regexp"
	"sort"
)

const ignoredFailuresKey = "monitoring.ignoredFailedServices"

var serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9@._:-]{1,128}$`)

// IgnoredFailedServices lists, per host, the systemd services whose failure
// the operator chose to ignore: they are left out of the failed-service
// count, its alert and the health checks.
func (s *Service) IgnoredFailedServices(ctx context.Context) (map[string][]string, error) {
	value := map[string][]string{}
	if _, err := s.getJSON(ctx, ignoredFailuresKey, &value); err != nil {
		return nil, err
	}
	return value, nil
}

// SetIgnoredFailedService adds or removes one service of one host and
// returns that host's list.
func (s *Service) SetIgnoredFailedService(ctx context.Context, hostID, service string, ignore bool) ([]string, error) {
	if hostID == "" || len(hostID) > 128 || !serviceNamePattern.MatchString(service) {
		return nil, fmt.Errorf("%w: service name", ErrInvalid)
	}
	all, err := s.IgnoredFailedServices(ctx)
	if err != nil {
		return nil, err
	}
	kept := []string{}
	for _, name := range all[hostID] {
		if name != service {
			kept = append(kept, name)
		}
	}
	if ignore {
		if len(kept) >= 100 {
			return nil, fmt.Errorf("%w: too many ignored services", ErrInvalid)
		}
		kept = append(kept, service)
	}
	sort.Strings(kept)
	if len(kept) == 0 {
		delete(all, hostID)
	} else {
		all[hostID] = kept
	}
	if err := s.setJSON(ctx, ignoredFailuresKey, all); err != nil {
		return nil, err
	}
	return kept, nil
}
