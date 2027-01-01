package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// A run is one assistant turn executing on the panel. It does not belong to
// the HTTP request that started it: a proxy closing a long connection, a page
// change or a reload only detach the viewer, who can attach again and read on
// from the last event seen. Only an explicit cancel stops the work.

const (
	// runMaxDuration bounds one run; a long build-and-deploy task runs for
	// hours, and a run waiting for its provider counts too (AG1).
	runMaxDuration = 8 * time.Hour
	runRetention   = 10 * time.Minute
	runMaxBytes    = 8 << 20
	// runMaxPerUser is the default of how many conversations one user runs
	// at once; the AI settings change it up to runMaxPerUserCeiling (DA5).
	runMaxPerUser        = 3
	runMaxPerUserCeiling = 8
	// runMaxRegistry is how many runs are held at least; it grows with the
	// per-user limit. Event buffers only fill as far as a run writes.
	runMaxRegistry = 4
	runPingEvery   = 15 * time.Second
)

var (
	ErrRunNotFound = errors.New("AI run not found")
	// ErrRunBusy means this conversation is already being worked on.
	ErrRunBusy = errors.New("AI run already active")
	// ErrRunLimit means the user already runs as many conversations as allowed.
	ErrRunLimit = fmt.Errorf("%w: too many running conversations", ErrRunBusy)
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
	evictedThrough int
	storedReplay   bool
	id             string
	userID         string
	conversationID string
	startedAt      time.Time
	cancel         context.CancelFunc

	mu         sync.Mutex
	entries    []runFrame // events still held; older ones dropped past runMaxBytes
	last       int        // sequence number of the newest event
	bytes      int
	paused     bool
	observer   runObserver
	done       bool
	finishedAt time.Time
	changed    chan struct{}
	expiry     *time.Timer
	viewers    int
	retired    bool
	afterView  func()
	// inbox holds what the person said while the run works (DA7.5).
	inbox runInbox
}

func (r *Run) ID() string { return r.id }

// View reports the run's state.
func (r *Run) View() RunView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RunView{ID: r.id, ConversationID: r.conversationID, StartedAt: r.startedAt, Done: r.done, Events: r.last}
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
	r.last++
	seq := r.last
	r.append(runFrame{seq: seq, data: []byte(frame)})
	observer := r.observer
	r.wake()
	r.mu.Unlock()
	if observer != nil {
		observer.observe(seq, []byte(frame))
	}
	return len(p), nil
}

// append keeps one event, dropping the oldest past runMaxBytes. Called with
// the lock held.
func (r *Run) append(frame runFrame) {
	r.entries = append(r.entries, frame)
	r.bytes += len(frame.data)
	for r.bytes > runMaxBytes && len(r.entries) > 1 {
		r.evictedThrough = r.entries[0].seq
		r.bytes -= len(r.entries[0].data)
		r.entries[0] = runFrame{}
		r.entries = r.entries[1:]
	}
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

// Check for an expired cursor under the same lock as the read. While the
// viewer waits for persistence there is no need to copy the retained tail.
func (r *Run) read(from int) (frames []runFrame, next int, done bool, changed <-chan struct{}, expired bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := sort.Search(len(r.entries), func(i int) bool { return r.entries[i].seq > from })
	if start < len(r.entries) {
		if r.entries[start].seq > from+1 && (from < r.evictedThrough || r.storedReplay && from > 0) {
			return nil, from, r.done, r.changed, true
		}
		frames = append(frames, r.entries[start:]...)
	}
	if r.last > from {
		from = r.last
	}
	return frames, from, r.done, r.changed, false
}

// Pump copies events to a viewer until the run ends or the viewer leaves.
// Leaving returns the viewer's context error and the run keeps working.
func (r *Run) Pump(ctx context.Context, output io.Writer, from int) error {
	r.mu.Lock()
	if r.retired {
		r.mu.Unlock()
		return ErrRunNotFound
	}
	if from < 0 {
		from = 0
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
		frames, next, done, changed, expired := r.read(from)
		if expired {
			if !done {
				// Only restore the authorised conversation once persistence has finished.
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-changed:
					continue
				case <-ping.C:
					if err := prepareWrite(); err != nil {
						return err
					}
					if _, err := io.WriteString(output, ": v8-ping\n\n"); err != nil {
						return err
					}
					flush()
					continue
				}
			}
			if err := prepareWrite(); err != nil {
				return err
			}
			_, _ = io.WriteString(output, "event: reset\ndata: {\"type\":\"reset\"}\n\n")
			flush()
			return errors.New("AI event history expired")
		}
		for _, frame := range frames {
			if err := prepareWrite(); err != nil {
				return err
			}
			if _, err := fmt.Fprintf(output, "id: %d\n%s", frame.seq, frame.data); err != nil {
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
	run.entries = nil
	run.bytes = 0
	return true

}

// StartRun begins work in the background, or returns the run already using
// this id so a retried request attaches instead of starting a second one.
// failure turns the work's error into the run's last event.
func (s *Service) StartRun(ctx context.Context, userID, runID, conversationID string, failure func(error) []byte, work func(context.Context, io.Writer) error) (*Run, error) {
	return s.StartRecordedRun(ctx, RunMeta{RunID: runID, UserID: userID, ConversationID: conversationID}, false, failure, work)
}

// StartRecordedRun is StartRun with what is recorded about the run. With
// resume, the run continues a stored one under the same id and its stored
// events are shown before the new ones.
func (s *Service) StartRecordedRun(ctx context.Context, meta RunMeta, resume bool, failure func(error) []byte, work func(context.Context, io.Writer) error) (*Run, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	runID, userID, conversationID := strings.TrimSpace(meta.RunID), strings.TrimSpace(meta.UserID), meta.ConversationID
	meta.RunID, meta.UserID = runID, userID
	if runID == "" || userID == "" {
		return nil, ErrInvalid
	}
	var stored []runFrame
	if resume && s.runsStored() {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		frames, err := s.storedFrames(loadCtx, runID)
		cancel()
		if err != nil {
			return nil, err
		}
		stored = frames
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
		finished := existing.done
		existing.mu.Unlock()
		if existing.userID != userID || expired {
			return nil, ErrRunNotFound
		}
		if !resume || !finished {
			return existing, nil
		}
		if !s.runs.remove(runID, existing) {
			return nil, ErrRunBusy
		}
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
	if active >= MaxRuns() {
		return nil, ErrRunLimit
	}
	if len(s.runs.items) >= runRegistryLimit() {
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
	for _, frame := range stored {
		run.append(frame)
		if frame.seq > run.last {
			run.last = frame.seq
		}
	}
	recorder := newRunRecorder(s, runID)
	recorder.stored = len(stored)
	run.observer = recorder
	if resume {
		s.setRunStatus(ctx, runID, RunRunning, "", false)
	} else {
		s.insertRun(ctx, meta, run.startedAt)
	}
	run.afterView = func() { s.runs.mu.Lock(); defer s.runs.mu.Unlock(); s.runs.prune(time.Now()) }
	s.runs.items[runID] = run
	go func() {
		defer cancel()
		var workErr error
		defer func() {
			recorder.close()
			recorder.flush(context.Background())
			run.mu.Lock()
			paused := run.paused
			run.mu.Unlock()
			status, failureText := recorder.finishStatus(workErr, errors.Is(runCtx.Err(), context.Canceled), paused)
			s.setRunStatus(context.Background(), runID, status, failureText, true)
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
			if recovered := recover(); recovered != nil {
				workErr = fmt.Errorf("AI run failed: %v", recovered)
				if failure != nil {
					_, _ = run.Write(failure(workErr))
				}
			}
		}()
		if err := work(runCtx, run); err != nil && !errors.Is(err, context.Canceled) {
			workErr = err
			if failure != nil {
				_, _ = run.Write(failure(err))
			}
		}
	}()
	return run, nil
}

// FindRun returns the user's run. A run no longer in memory (finished long
// ago, or from before a restart) is read back from storage, finished.
func (s *Service) FindRun(userID, runID string) (*Run, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	runID = strings.TrimSpace(runID)
	s.runs.mu.Lock()
	s.runs.prune(time.Now())
	run, ok := s.runs.items[runID]
	s.runs.mu.Unlock()
	if ok && run.userID == userID {
		run.mu.Lock()
		expired := run.done && time.Since(run.finishedAt) > runRetention
		run.mu.Unlock()
		if !expired {
			return run, nil
		}
	}
	if ok && run.userID != userID {
		return nil, ErrRunNotFound
	}
	if !s.runsStored() {
		return nil, ErrRunNotFound
	}
	loadCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.replayRun(loadCtx, userID, runID)
}

// CancelRun stops a run, including the tool it is waiting for. A run that
// is no longer working but still open (paused, waiting on a card nobody
// answered, or interrupted and not continued) is closed as cancelled, so it
// leaves the task tray.
func (s *Service) CancelRun(userID, runID string) error {
	run, err := s.FindRun(userID, runID)
	if err != nil {
		return err
	}
	run.mu.Lock()
	done := run.done
	run.mu.Unlock()
	if done {
		s.closeStoredRun(userID, run.id)
		return nil
	}
	run.cancel()
	return nil
}

// closeStoredRun marks one of the user's open runs cancelled. A run that
// already finished keeps its status.
func (s *Service) closeStoredRun(userID, runID string) {
	if !s.runsStored() {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := formatTime(time.Now())
	_, _ = s.db.ExecContext(writeCtx, `UPDATE ai_runs SET status=?, updated_at=?, finished_at=? WHERE id=? AND user_id=? AND status IN (?,?,?)`, RunCancelled, now, now, runID, userID, RunPaused, RunWaiting, RunInterrupted)
}

// PauseRun stops a run so it can be continued later; it is recorded as
// paused instead of cancelled.
func (s *Service) PauseRun(userID, runID string) error {
	run, err := s.FindRun(userID, runID)
	if err != nil {
		return err
	}
	run.mu.Lock()
	done := run.done
	run.paused = true
	run.mu.Unlock()
	if done {
		return ErrRunNotResumable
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

// runRegistryLimit is how many runs the panel holds at once.
func runRegistryLimit() int {
	return max(runMaxRegistry, MaxRuns()+2)
}
