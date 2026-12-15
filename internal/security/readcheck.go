package security

import (
	"context"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"strings"
	"time"
)

type precheckFlight struct {
	done    chan struct{}
	result  PrecheckResult
	err     error
	expires time.Time
}

// The only automatic retry is for a typed lost connection during a read. Do
// not reuse this for policy changes, package operations or firewall actions.
func retryHostRead(ctx context.Context, read func() error) error {
	err := read()
	if !errors.Is(err, ErrHostUnavailable) || ctx.Err() != nil {
		return err
	}
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return read()
	}
}

func (s *Service) sharedPrecheck(ctx context.Context, hostID string) (PrecheckResult, error) {
	state := s.state()
	state.mu.Lock()
	if state.prechecks == nil {
		state.prechecks = map[string]*precheckFlight{}
	}
	if flight := state.prechecks[hostID]; flight != nil {
		if flight.expires.IsZero() || s.now().Before(flight.expires) {
			state.mu.Unlock()
			select {
			case <-ctx.Done():
				return PrecheckResult{}, ctx.Err()
			case <-flight.done:
				result := flight.result
				result.Problems = append([]string{}, result.Problems...)
				return result, flight.err
			}
		}
		delete(state.prechecks, hostID)
	}
	for id, f := range state.prechecks {
		if !f.expires.IsZero() && !s.now().Before(f.expires) {
			delete(state.prechecks, id)
		}
	}
	flight := &precheckFlight{done: make(chan struct{})}
	shared := len(state.prechecks) < 256
	if shared {
		state.prechecks[hostID] = flight
	}
	state.mu.Unlock()
	var result PrecheckResult
	err := retryHostRead(ctx, func() error {
		output, code, err := s.run(cmdledger.WithRoutine(ctx, true), hostID, asRoot(precheckScript), 15*time.Second)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("%w: precheck exited %d", ErrCheckFailed, code)
		}
		result = parsePrecheck(output)
		if result.OS == "" || result.PackageManager == "" || !strings.Contains(output, "__PRECHECK_END__") {
			return fmt.Errorf("%w: incomplete precheck response", ErrCheckFailed)
		}
		result.CheckedAt = s.now()
		return nil
	})
	state.mu.Lock()
	flight.result, flight.err = result, err
	flight.expires = s.now().Add(15 * time.Second)
	if err != nil && shared {
		delete(state.prechecks, hostID)
	}
	close(flight.done)
	state.mu.Unlock()
	return result, err
}
