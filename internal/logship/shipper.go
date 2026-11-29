package logship

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// Collector reads one source. Collect returns the events after cursor (their
// Source and Seq are filled in by the Shipper) and the cursor after them.
type Collector interface {
	Source() string
	Collect(ctx context.Context, cursor string, now time.Time) (Result, error)
}

// Result is what one collection found.
type Result struct {
	Events []protocol.LogEvent
	Cursor string
	Mode   string
}

// SendFunc ships a batch and returns, per source, the highest sequence the
// panel has stored.
type SendFunc func(ctx context.Context, sources []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, error)

const (
	// DefaultMaxBuffer bounds the on-disk buffer while the panel is away.
	DefaultMaxBuffer = 50 << 20
	maxBatchEvents   = 500
	maxBatchBytes    = 768 << 10
	// clockJumpLimit is how far the wall clock may move against the
	// monotonic clock between two cycles before it is reported.
	clockJumpLimit = 2 * time.Minute
	agentSource    = "agent"
)

type sourceState struct {
	Epoch  string `json:"epoch"`
	Seq    int64  `json:"seq"`
	Cursor string `json:"cursor,omitempty"`
}

type stateFile struct {
	Sources map[string]*sourceState `json:"sources"`
}

// Shipper collects, numbers, buffers and ships host events.
type Shipper struct {
	Dir        string
	Collectors []Collector
	Send       SendFunc
	MaxBuffer  int64
	Interval   time.Duration
	Now        func() time.Time
	// StartFields are added to the agent_start event (e.g. "ledger": "1"
	// once this Agent keeps a command ledger).
	StartFields map[string]string
	// Configure, when set, replaces Collectors before every collection (the
	// operational shipper follows the panel's list of sources).
	Configure func() []Collector
	// CycleLimit caps the lines one collection keeps; the rest are counted
	// as dropped and never numbered, so the panel sees no gap.
	CycleLimit int
	// Quiet leaves out the Agent start, stop and clock events (they belong
	// to the audit shipper).
	Quiet bool

	mu       sync.Mutex
	loaded   bool
	state    stateFile
	pending  []protocol.LogEvent
	sizes    []int
	buffered int64
	dropped  map[string]int64
	errs     map[string]string
	modes    map[string]string
	lastTick time.Time
}

func (s *Shipper) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Shipper) maxBuffer() int64 {
	if s.MaxBuffer > 0 {
		return s.MaxBuffer
	}
	return DefaultMaxBuffer
}

func newEpoch() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return strconv.FormatInt(time.Now().Unix(), 36) + "-" + hex.EncodeToString(raw)
}

func (s *Shipper) statePath() string { return filepath.Join(s.Dir, "state.json") }
func (s *Shipper) spoolPath() string { return filepath.Join(s.Dir, "spool.jsonl") }

// load reads the state and buffer once. A missing or unreadable state starts
// new epochs, which the panel records as a reset rather than a gap.
func (s *Shipper) load() error {
	if s.loaded {
		return nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	s.state = stateFile{Sources: map[string]*sourceState{}}
	if raw, err := os.ReadFile(s.statePath()); err == nil {
		_ = json.Unmarshal(raw, &s.state)
		if s.state.Sources == nil {
			s.state.Sources = map[string]*sourceState{}
		}
	}
	s.dropped, s.errs, s.modes = map[string]int64{}, map[string]string{}, map[string]string{}
	if file, err := os.Open(s.spoolPath()); err == nil {
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64<<10), 1<<20)
		for scanner.Scan() {
			var event protocol.LogEvent
			if json.Unmarshal(scanner.Bytes(), &event) == nil && event.Source != "" {
				// Only events of the sources' current epochs are still wanted.
				if state := s.state.Sources[event.Source]; state != nil && event.Seq <= state.Seq {
					s.pending = append(s.pending, event)
					s.sizes = append(s.sizes, len(scanner.Bytes())+1)
					s.buffered += int64(len(scanner.Bytes()) + 1)
				}
			}
		}
		file.Close()
	}
	s.loaded = true
	return nil
}

func (s *Shipper) source(name string) *sourceState {
	state := s.state.Sources[name]
	if state == nil {
		state = &sourceState{Epoch: newEpoch()}
		s.state.Sources[name] = state
	}
	return state
}

func writeAtomic(path string, data []byte) error {
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func (s *Shipper) saveState() error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	return writeAtomic(s.statePath(), raw)
}

func (s *Shipper) appendSpool(lines [][]byte) error {
	if len(lines) == 0 {
		return nil
	}
	file, err := os.OpenFile(s.spoolPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	for _, line := range lines {
		if _, err = file.Write(append(line, '\n')); err != nil {
			file.Close()
			return err
		}
	}
	return file.Close()
}

func (s *Shipper) rewriteSpool() error {
	buffer := make([]byte, 0, s.buffered)
	for _, event := range s.pending {
		raw, err := json.Marshal(event)
		if err != nil {
			continue
		}
		buffer = append(append(buffer, raw...), '\n')
	}
	return writeAtomic(s.spoolPath(), buffer)
}

// add numbers events for a source and buffers them. It returns the lines to
// append to the spool.
func (s *Shipper) add(name string, events []protocol.LogEvent, now time.Time) [][]byte {
	state := s.source(name)
	lines := make([][]byte, 0, len(events))
	for _, event := range events {
		state.Seq++
		event.Source, event.Seq = name, state.Seq
		if event.Time == "" {
			event.Time = now.UTC().Format(time.RFC3339Nano)
		}
		if event.Kind != KindAgentCommand {
			// A ledger entry was redacted before it was signed: its text must
			// arrive as signed.
			event.Message = audit.Redact(event.Message)
		}
		event.Target = audit.Redact(event.Target)
		for key, value := range event.Fields {
			event.Fields[key] = audit.Redact(value)
		}
		raw, err := json.Marshal(event)
		if err != nil {
			continue
		}
		s.pending = append(s.pending, event)
		s.sizes = append(s.sizes, len(raw)+1)
		s.buffered += int64(len(raw) + 1)
		lines = append(lines, raw)
	}
	return lines
}

// trim drops the oldest buffered events beyond the limit; the panel sees the
// missing sequence numbers as a gap.
func (s *Shipper) trim() bool {
	trimmed := false
	for s.buffered > s.maxBuffer() && len(s.pending) > 0 {
		s.dropped[s.pending[0].Source]++
		s.buffered -= int64(s.sizes[0])
		s.pending, s.sizes = s.pending[1:], s.sizes[1:]
		trimmed = true
	}
	return trimmed
}

// Emit buffers an event the Agent itself produced (start, stop, clock jump).
func (s *Shipper) Emit(event protocol.LogEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	lines := s.add(agentSource, []protocol.LogEvent{event}, s.now())
	if err := s.appendSpool(lines); err != nil {
		return err
	}
	return s.saveState()
}

// collect runs every collector once and buffers what they found.
func (s *Shipper) collect(ctx context.Context, now time.Time) error {
	if s.Configure != nil {
		s.Collectors = s.Configure()
	}
	if !s.Quiet && !s.lastTick.IsZero() {
		monotonic := now.Sub(s.lastTick)
		wall := now.Round(0).Sub(s.lastTick.Round(0))
		if drift := wall - monotonic; drift > clockJumpLimit || drift < -clockJumpLimit {
			seconds := strconv.FormatInt(int64(drift/time.Second), 10)
			event := ev(KindClockJump, "", "", "", "", "系统时钟跳变 "+seconds+" 秒 / system clock jumped "+seconds+" s", map[string]string{"seconds": seconds})
			if err := s.appendSpool(s.add(agentSource, []protocol.LogEvent{event}, now)); err != nil {
				return err
			}
		}
	}
	s.lastTick = now
	kept := 0
	for _, collector := range s.Collectors {
		name := collector.Source()
		state := s.source(name)
		result, err := collector.Collect(ctx, state.Cursor, now)
		if result.Mode != "" {
			s.modes[name] = result.Mode
		}
		if err != nil {
			s.errs[name] = audit.Redact(err.Error())
		} else {
			delete(s.errs, name)
		}
		events := result.Events
		if s.CycleLimit > 0 {
			if room := s.CycleLimit - kept; len(events) > room {
				room = max(room, 0)
				s.dropped[name] += int64(len(events) - room)
				events = events[:room]
			}
			kept += len(events)
		}
		if err = s.appendSpool(s.add(name, events, now)); err != nil {
			return err
		}
		if result.Cursor != "" {
			state.Cursor = result.Cursor
		}
	}
	if s.trim() {
		if err := s.rewriteSpool(); err != nil {
			return err
		}
	}
	return s.saveState()
}

// states describes every source; BufferBytes counts what stays buffered
// after the first sending events (the batch on its way).
func (s *Shipper) states(sending int) []protocol.LogSourceState {
	perSource := map[string]int64{}
	for index, event := range s.pending {
		if index >= sending {
			perSource[event.Source] += int64(s.sizes[index])
		}
	}
	names := make([]string, 0, len(s.state.Sources))
	for name := range s.state.Sources {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]protocol.LogSourceState, 0, len(names))
	for _, name := range names {
		out = append(out, protocol.LogSourceState{Source: name, Epoch: s.state.Sources[name].Epoch, Mode: s.modes[name], BufferBytes: perSource[name], Dropped: s.dropped[name], Error: s.errs[name]})
	}
	return out
}

// ship sends buffered events until the buffer is empty or a send fails.
func (s *Shipper) ship(ctx context.Context) error {
	if s.Send == nil {
		return errors.New("no sender")
	}
	for rounds := 0; rounds < 20; rounds++ {
		batch, size := []protocol.LogEvent{}, 0
		for index, event := range s.pending {
			if len(batch) == maxBatchEvents || size+s.sizes[index] > maxBatchBytes && len(batch) > 0 {
				break
			}
			batch, size = append(batch, event), size+s.sizes[index]
		}
		accepted, err := s.Send(ctx, s.states(len(batch)), batch)
		if err != nil {
			return err
		}
		keep, sizes, removed := s.pending[:0:0], s.sizes[:0:0], 0
		for index, event := range s.pending {
			if seq, ok := accepted[event.Source]; ok && event.Seq <= seq {
				s.buffered -= int64(s.sizes[index])
				removed++
				continue
			}
			keep, sizes = append(keep, event), append(sizes, s.sizes[index])
		}
		s.pending, s.sizes = keep, sizes
		if removed > 0 {
			if err = s.rewriteSpool(); err != nil {
				return err
			}
		}
		if len(s.pending) == 0 || removed == 0 {
			return nil
		}
	}
	return nil
}

// Cycle collects once and ships what is buffered.
func (s *Shipper) Cycle(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	collectErr := s.collect(ctx, s.now())
	if err := s.ship(ctx); err != nil {
		return err
	}
	return collectErr
}

// Run ships until ctx ends: an agent_start event first, a cycle every
// Interval, and an agent_stop event (sent within a few seconds) at the end.
func (s *Shipper) Run(ctx context.Context, version string, report func(error)) {
	interval := s.Interval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	start := map[string]string{"version": version}
	for key, value := range s.StartFields {
		start[key] = value
	}
	if !s.Quiet {
		if err := s.Emit(ev(KindAgentStart, "", "", "", "", "Agent "+version+" 已启动 / started", start)); err != nil && report != nil {
			report(err)
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Cycle(ctx); err != nil && report != nil && ctx.Err() == nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			if !s.Quiet {
				_ = s.Emit(ev(KindAgentStop, "", "", "", "", "Agent "+version+" 正在停止 / stopping", map[string]string{"version": version}))
			}
			stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			s.mu.Lock()
			_ = s.ship(stopCtx)
			s.mu.Unlock()
			cancel()
			return
		case <-ticker.C:
		}
	}
}
