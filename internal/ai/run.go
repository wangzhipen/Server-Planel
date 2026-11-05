package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A run is one assistant turn executing on the panel. It does not belong to
// the HTTP request that started it: a proxy closing a long connection, a page
// change or a reload only detach the viewer, who can attach again and read on
// from the last event seen. Only an explicit cancel stops the work.

const (
	runMaxDuration = 2 * time.Hour
	runRetention   = 10 * time.Minute
	runMaxBytes    = 8 << 20
	runMaxPerUser  = 4
	runMaxRegistry = 4 // reserves at most 32MiB of event buffers across users
	runPingEvery   = 15 * time.Second
)

var (
	ErrRunNotFound = errors.New("AI run not found")
	// ErrRunBusy means this conversation is already being worked on.
	ErrRunBusy = errors.New("AI run already active")
)

// RunView is what a browser needs to attach to a run.
type RunView struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId,omitempty"`
	StartedAt      time.Time `json:"startedAt"`
	Done           bool      `json:"done"`
	Events         int       `json:"events"`
}

// Run buffers the events of one turn for whoever is watching it.
type Run struct {
	id             string
	userID         string
	conversationID string
	startedAt      time.Time
	cancel         context.CancelFunc

	mu         sync.Mutex
	frames     [][]byte
	base       int // events dropped from the front to stay under runMaxBytes
	bytes      int
	done       bool
	finishedAt time.Time
	changed    chan struct{}
	expiry     *time.Timer
	viewers    int
	retired    bool
	afterView  func()
}

func (r *Run) ID() string { return r.id }

// View reports the run's state.
func (r *Run) View() RunView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RunView{ID: r.id, ConversationID: r.conversationID, StartedAt: r.startedAt, Done: r.done, Events: r.base + len(r.frames)}
}

// Write records one SSE event. Keepalive comments and flush padding exist for
// the transport, so they are added by Pump, not stored.
func (r *Run) Write(p []byte) (int, error) {
	frame := string(p)
	if strings.HasPrefix(frame, ":") {
		return len(p), nil
	}
	if index := strings.Index(frame, "\n\n: v8-flush"); index >= 0 {
		frame = frame[:index+2]
	}
	if len(frame) > runMaxBytes {
		return 0, errors.New("AI event exceeds run buffer capacity")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frames = append(r.frames, []byte(frame))
	r.bytes += len(frame)
	for r.bytes > runMaxBytes && len(r.frames) > 1 {
		r.bytes -= len(r.frames[0])
		r.frames[0] = nil
		r.frames = r.frames[1:]
		r.base++
	}
	r.wake()
	return len(p), nil
}

func (r *Run) wake() {
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *Run) finish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	r.finishedAt = time.Now()
	r.wake()
}

func (r *Run) read(from int) (frames [][]byte, next int, done bool, changed <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if from < r.base {
		from = r.base
	}
	if index := from - r.base; index < len(r.frames) {
		frames = append(frames, r.frames[index:]...)
		from = r.base + len(r.frames)
	}
	return frames, from, r.done, r.changed
}

// Pump copies events to a viewer until the run ends or the viewer leaves.
// Leaving returns the viewer's context error and the run keeps working.
func (r *Run) Pump(ctx context.Context, output io.Writer, from int) error {
	r.mu.Lock()
	if r.retired {
		r.mu.Unlock()
		return ErrRunNotFound
	}
	r.viewers++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.viewers--
		idle := r.viewers == 0
		after := r.afterView
		r.mu.Unlock()
		if idle && after != nil {
			after()
		}
	}()

	var controller *http.ResponseController
	if writer, ok := output.(http.ResponseWriter); ok {
		controller = http.NewResponseController(writer)
		defer controller.SetWriteDeadline(time.Time{})
	}
	prepareWrite := func() error {
		if controller == nil {
			return nil
		}
		deadline := time.Now().Add(30 * time.Second)
		r.mu.Lock()
		if r.done {
			expires := r.finishedAt.Add(runRetention)
			if expires.Before(deadline) {
				deadline = expires
			}
		}
		r.mu.Unlock()
		return controller.SetWriteDeadline(deadline)
	}
	flush := func() {
		if flusher, ok := output.(interface{ Flush() }); ok {
			flusher.Flush()
		}
	}
	ping := time.NewTicker(runPingEvery)
	defer ping.Stop()
	for {
		frames, next, done, changed := r.read(from)
		for index, frame := range frames {
			if err := prepareWrite(); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(output, "id: %d\n%s", next-len(frames)+index+1, frame); err != nil {
				return err
			}
		}
		if len(frames) > 0 {
			// Some proxies hold small chunks back; pad after each batch.
			if err := prepareWrite(); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(output, ": v8-flush%*s\n\n", streamFlushPaddingSize, ""); err != nil {
				return err
			}
			flush()
		}
		from = next
		if done {
			// Nothing is written after a run finishes, and nothing will wake
			// this loop again. A stream that closes without this is a dropped
			// connection.
			if err := prepareWrite(); err != nil {
				return err
			}
			if _, err := io.WriteString(output, "data: [DONE]\n\n"); err != nil {
				return err
			}
			flush()
			return nil
		}
		select {
		case <-changed:
		case <-ping.C:
			if err := prepareWrite(); err != nil {
				return err
			}
			if _, err := io.WriteString(output, ": v8-ping\n\n"); err != nil {
				return err
			}
			flush()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type runRegistry struct {
	mu    sync.Mutex
	items map[string]*Run
}

func (g *runRegistry) prune(now time.Time) {
	for id, run := range g.items {
		run.mu.Lock()
		expired := run.done && now.Sub(run.finishedAt) > runRetention
		run.mu.Unlock()
		if expired {
			g.remove(id, run)
		}
	}
}

// remove is called with the registry lock and releases retained payloads.
func (g *runRegistry) remove(id string, run *Run) bool {
	run.mu.Lock()
	defer run.mu.Unlock()
	// Existing slow viewers must drain the tail before its buffers disappear.
	if run.viewers > 0 {
		return false
	}
	delete(g.items, id)
	if run.expiry != nil {
		run.expiry.Stop()
	}
	run.retired = true
	run.base += len(run.frames)
	run.frames = nil
	run.bytes = 0
	return true

}

// StartRun begins work in the background, or returns the run already using
// this id so a retried request attaches instead of starting a second one.
// failure turns the work's error into the run's last event.
func (s *Service) StartRun(ctx context.Context, userID, runID, conversationID string, failure func(error) []byte, work func(context.Context, io.Writer) error) (*Run, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	runID, userID = strings.TrimSpace(runID), strings.TrimSpace(userID)
	if runID == "" || userID == "" {
		return nil, ErrInvalid
	}
	s.runs.mu.Lock()
	defer s.runs.mu.Unlock()
	if s.runs.items == nil {
		s.runs.items = map[string]*Run{}
	}
	s.runs.prune(time.Now())
	if existing, ok := s.runs.items[runID]; ok {
		existing.mu.Lock()
		expired := existing.done && time.Since(existing.finishedAt) > runRetention
		existing.mu.Unlock()
		if existing.userID != userID || expired {
			return nil, ErrRunNotFound
		}
		return existing, nil
	}
	active := 0
	for _, run := range s.runs.items {
		run.mu.Lock()
		running := !run.done
		run.mu.Unlock()
		if !running || run.userID != userID {
			continue
		}
		if conversationID != "" && run.conversationID == conversationID {
			return nil, ErrRunBusy
		}
		active++
	}
	if active >= runMaxPerUser {
		return nil, ErrRunBusy
	}
	if len(s.runs.items) >= runMaxRegistry {
		var oldest *Run
		for _, r := range s.runs.items {
			r.mu.Lock()
			done := r.done && r.viewers == 0
			r.mu.Unlock()
			if done && (oldest == nil || r.startedAt.Before(oldest.startedAt)) {
				oldest = r
			}
		}
		if oldest == nil {
			return nil, ErrRunBusy
		}
		if !s.runs.remove(oldest.id, oldest) {
			return nil, ErrRunBusy
		}
	}
	runCtx, cancel := context.WithTimeout(WithRequestID(context.WithoutCancel(ctx), runID), runMaxDuration)
	run := &Run{id: runID, userID: userID, conversationID: conversationID, startedAt: time.Now().UTC(), cancel: cancel, changed: make(chan struct{})}
	run.afterView = func() { s.runs.mu.Lock(); defer s.runs.mu.Unlock(); s.runs.prune(time.Now()) }
	s.runs.items[runID] = run
	go func() {
		defer cancel()
		defer func() {
			s.runs.mu.Lock()
			defer s.runs.mu.Unlock()
			run.finish()
			// Independent expiry: no future request is needed for reclamation.
			run.expiry = time.AfterFunc(runRetention, func() {
				s.runs.mu.Lock()
				defer s.runs.mu.Unlock()
				if s.runs.items[runID] == run {
					s.runs.remove(runID, run)
				}
			})
		}()
		defer func() {
			if recovered := recover(); recovered != nil && failure != nil {
				_, _ = run.Write(failure(fmt.Errorf("AI run failed: %v", recovered)))
			}
		}()
		if err := work(runCtx, run); err != nil && failure != nil && !errors.Is(err, context.Canceled) {
			_, _ = run.Write(failure(err))
		}
	}()
	return run, nil
}

// FindRun returns the user's run.
func (s *Service) FindRun(userID, runID string) (*Run, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	s.runs.mu.Lock()
	defer s.runs.mu.Unlock()
	s.runs.prune(time.Now())
	run, ok := s.runs.items[strings.TrimSpace(runID)]
	if !ok || run.userID != userID {
		return nil, ErrRunNotFound
	}
	run.mu.Lock()
	expired := run.done && time.Since(run.finishedAt) > runRetention
	run.mu.Unlock()
	if expired {
		return nil, ErrRunNotFound
	}
	return run, nil
}

// CancelRun stops a run, including the tool it is waiting for.
func (s *Service) CancelRun(userID, runID string) error {
	run, err := s.FindRun(userID, runID)
	if err != nil {
		return err
	}
	run.cancel()
	return nil
}

// ActiveRuns lists the user's unfinished runs, for one conversation or all.
func (s *Service) ActiveRuns(userID, conversationID string) []RunView {
	if s == nil {
		return nil
	}
	s.runs.mu.Lock()
	defer s.runs.mu.Unlock()
	s.runs.prune(time.Now())
	views := []RunView{}
	for _, run := range s.runs.items {
		if run.userID != userID || (conversationID != "" && run.conversationID != conversationID) {
			continue
		}
		if view := run.View(); !view.Done {
			views = append(views, view)
		}
	}
	return views
}

// Wait returns only when the worker actually ends, not when cancellation is
// merely requested. Uncooperative tools remain observable until they finish.
func (r *Run) Wait(ctx context.Context) error {
	for {
		r.mu.Lock()
		done, changed := r.done, r.changed
		r.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
