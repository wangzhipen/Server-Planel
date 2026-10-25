// Package batchexec runs one command on several hosts at once (eight at a
// time) and keeps each host's output for an hour, for the terminal page's
// "run on several hosts".
package batchexec

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var (
	ErrInvalid  = errors.New("invalid batch command")
	ErrNotFound = errors.New("batch not found")
)

const (
	maxHosts    = 100
	concurrency = 8
	keepFor     = time.Hour
)

// Result is one host's run.
type Result struct {
	HostID     string `json:"hostId"`
	HostName   string `json:"hostName"`
	State      string `json:"state"` // queued | running | success | failed
	ExitCode   int    `json:"exitCode"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"durationMs"`
}

// Batch is one command over several hosts.
type Batch struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Command   string    `json:"command"`
	CreatedAt time.Time `json:"createdAt"`
	Done      bool      `json:"done"`
	Results   []Result  `json:"results"`
}

type Service struct {
	Exec  func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)
	Hosts interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
	}
	// Record audits each host's run.
	Record func(user hosts.User, hostID, command string, result hostexec.Result, err error)

	mu      sync.Mutex
	batches map[string]*Batch
}

// Start runs command on hostIDs in the background.
func (s *Service) Start(user hosts.User, hostIDs []string, command string, timeoutSeconds int) (Batch, error) {
	command = strings.TrimSpace(command)
	if s == nil || s.Exec == nil || s.Hosts == nil {
		return Batch{}, errors.New("batch commands are unavailable")
	}
	if command == "" || len(command) > 8000 {
		return Batch{}, fmt.Errorf("%w: command", ErrInvalid)
	}
	if timeoutSeconds <= 0 || timeoutSeconds > 1800 {
		timeoutSeconds = 120
	}
	accessible, err := s.Hosts.AccessibleHosts(user)
	if err != nil {
		return Batch{}, err
	}
	names := map[string]string{}
	for _, host := range accessible {
		if host.Enabled {
			names[host.ID] = host.Name
			if names[host.ID] == "" {
				names[host.ID] = host.Address
			}
		}
	}
	seen := map[string]bool{}
	results := []Result{}
	for _, id := range hostIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		name, ok := names[id]
		if !ok {
			return Batch{}, fmt.Errorf("%w: unknown or disabled host %s", ErrInvalid, id)
		}
		seen[id] = true
		results = append(results, Result{HostID: id, HostName: name, State: "queued", ExitCode: -1})
	}
	if len(results) == 0 || len(results) > maxHosts {
		return Batch{}, fmt.Errorf("%w: pick 1 to %d hosts", ErrInvalid, maxHosts)
	}
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	batch := &Batch{ID: hex.EncodeToString(raw), UserID: user.ID, Command: command, CreatedAt: time.Now().UTC(), Results: results}
	s.mu.Lock()
	if s.batches == nil {
		s.batches = map[string]*Batch{}
	}
	for id, old := range s.batches {
		if time.Since(old.CreatedAt) > keepFor {
			delete(s.batches, id)
		}
	}
	s.batches[batch.ID] = batch
	snapshot := copyBatch(batch)
	s.mu.Unlock()
	go s.run(user, batch, time.Duration(timeoutSeconds)*time.Second)
	return snapshot, nil
}

func (s *Service) run(user hosts.User, batch *Batch, timeout time.Duration) {
	slots := make(chan struct{}, concurrency)
	var wait sync.WaitGroup
	for index := range batch.Results {
		wait.Add(1)
		slots <- struct{}{}
		go func(index int) {
			defer wait.Done()
			defer func() { <-slots }()
			s.update(batch, index, func(result *Result) { result.State = "running" })
			hostID := batch.Results[index].HostID
			ctx, cancel := context.WithTimeout(context.Background(), timeout+30*time.Second)
			outcome, err := s.Exec(ctx, user, hostID, batch.Command, timeout)
			cancel()
			if s.Record != nil {
				s.Record(user, hostID, batch.Command, outcome, err)
			}
			s.update(batch, index, func(result *Result) {
				result.ExitCode, result.DurationMS = outcome.ExitCode, outcome.DurationMS
				result.Output = clip(outcome.Output, 64*1024)
				switch {
				case err != nil:
					result.State, result.Error = "failed", err.Error()
				case outcome.TimedOut:
					result.State, result.Error = "failed", "timed out"
				case outcome.ExitCode != 0:
					result.State = "failed"
				default:
					result.State = "success"
				}
			})
		}(index)
	}
	wait.Wait()
	s.mu.Lock()
	batch.Done = true
	s.mu.Unlock()
}

func (s *Service) update(batch *Batch, index int, change func(*Result)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&batch.Results[index])
}

// Get returns a batch to the user who started it (or an administrator).
func (s *Service) Get(user hosts.User, id string) (Batch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	batch, ok := s.batches[id]
	if !ok || batch.UserID != user.ID && user.Role != "admin" {
		return Batch{}, ErrNotFound
	}
	return copyBatch(batch), nil
}

func copyBatch(batch *Batch) Batch {
	out := *batch
	out.Results = append([]Result(nil), batch.Results...)
	return out
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "\n…"
}
