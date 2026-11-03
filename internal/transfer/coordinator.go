package transfer

import (
	"context"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

type sessionOpener interface {
	Open(context.Context, hosts.User, string, agentsession.Purpose) (agentsession.Session, error)
	Close(string)
}
type channelOpener interface {
	Open(agentsession.Session) (*agenttunnel.Channel, error)
	Close(string)
}

// contextOpener is implemented by the real tunnel manager; the channel lives
// as long as the context passed here.
type contextOpener interface {
	OpenContext(context.Context, agentsession.Session) (*agenttunnel.Channel, error)
}

// channelOpenTimeout bounds opening an Agent channel (directly or through
// the Relay); without it an unanswered dial left the task running forever.
const channelOpenTimeout = 30 * time.Second

// openChannel opens a channel bound to the transfer's context and gives up,
// cancelling the transfer, if the open does not return in time.
func (c *Coordinator) openChannel(ctx context.Context, stop context.CancelFunc, session agentsession.Session) (*agenttunnel.Channel, error) {
	type result struct {
		channel *agenttunnel.Channel
		err     error
	}
	done := make(chan result, 1)
	go func() {
		if opener, ok := c.tunnel.(contextOpener); ok {
			channel, err := opener.OpenContext(ctx, session)
			done <- result{channel, err}
			return
		}
		channel, err := c.tunnel.Open(session)
		done <- result{channel, err}
	}()
	timer := time.NewTimer(channelOpenTimeout)
	defer timer.Stop()
	select {
	case value := <-done:
		return value.channel, value.err
	case <-timer.C:
		stop()
		return nil, errors.New("timed out opening the Agent channel")
	}
}

// CompletionHandler receives only a persisted terminal transfer outcome.
// It is intentionally invoked outside the relay's data path.
type CompletionHandler func(context.Context, hosts.User, Task)

type Coordinator struct {
	service    *Service
	sessions   sessionOpener
	tunnel     channelOpener
	mu         sync.Mutex
	cancels    map[string]context.CancelFunc
	reasons    map[string]Status
	agents     map[string]map[string]struct{}
	OnComplete CompletionHandler
}

func NewCoordinator(service *Service, sessions sessionOpener, tunnel channelOpener) *Coordinator {
	return &Coordinator{service: service, sessions: sessions, tunnel: tunnel, cancels: map[string]context.CancelFunc{}, reasons: map[string]Status{}, agents: map[string]map[string]struct{}{}}
}
func (c *Coordinator) Cancel(id string) {
	c.mu.Lock()
	if stop := c.cancels[id]; stop != nil {
		c.reasons[id] = Cancelled
		stop()
	}
	c.mu.Unlock()
}
func (c *Coordinator) Run(parent context.Context, user hosts.User, id string) (err error) {
	// A bug in one transfer must fail that transfer, not crash the panel.
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("transfer %s: crashed: %v\n%s", id, recovered, debug.Stack())
			_ = c.mark(id, Failed)
			err = fmt.Errorf("transfer crashed: %v", recovered)
		}
	}()
	t, err := c.service.Get(parent, id)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	if t.UserID != user.ID {
		return fmt.Errorf("transfer access denied: task owner %q, caller %q", t.UserID, user.ID)
	}
	if err := c.service.Authorize(parent, t); err != nil {
		_ = c.mark(id, Failed)
		return err
	}
	ctx, stop := context.WithCancel(parent)
	c.mu.Lock()
	c.cancels[id] = stop
	c.mu.Unlock()
	defer func() {
		stop()
		c.reportCompletion(user, id)
		c.mu.Lock()
		delete(c.cancels, id)
		delete(c.reasons, id)
		delete(c.agents, id)
		c.mu.Unlock()
	}()
	sourceSession, err := c.sessions.Open(ctx, user, t.SourceHostID, agentsession.Transfer)
	if err != nil {
		log.Printf("transfer %s: %s: %v", id, "open a session on the source host", err)
		_ = c.mark(t.ID, Interrupted)
		return err
	}
	defer c.sessions.Close(sourceSession.ID)
	destinationSession, err := c.sessions.Open(ctx, user, t.DestinationHostID, agentsession.Transfer)
	if err != nil {
		log.Printf("transfer %s: %s: %v", id, "open a session on the destination host", err)
		_ = c.mark(t.ID, Interrupted)
		return err
	}
	defer c.sessions.Close(destinationSession.ID)
	log.Printf("transfer %s: starting %s -> %s", id, t.SourceHostID, t.DestinationHostID)
	source, err := c.openChannel(ctx, stop, sourceSession)
	if err != nil {
		log.Printf("transfer %s: %s: %v", id, "open the source channel", err)
		_ = c.mark(t.ID, Interrupted)
		return err
	}
	defer c.tunnel.Close(sourceSession.ID)
	destination, err := c.openChannel(ctx, stop, destinationSession)
	if err != nil {
		log.Printf("transfer %s: %s: %v", id, "open the destination channel", err)
		_ = c.mark(t.ID, Interrupted)
		return err
	}
	defer c.tunnel.Close(destinationSession.ID)
	c.mu.Lock()
	c.agents[id] = map[string]struct{}{sourceSession.AgentID: {}, destinationSession.AgentID: {}}
	c.mu.Unlock()
	if err = awaitOpened(ctx, source); err != nil {
		log.Printf("transfer %s: %s: %v", id, "source Agent did not open the channel", err)
		_ = c.mark(t.ID, Interrupted)
		return err
	}
	if err = awaitOpened(ctx, destination); err != nil {
		log.Printf("transfer %s: %s: %v", id, "destination Agent did not open the channel", err)
		_ = c.mark(t.ID, Interrupted)
		return err
	}
	_, _ = c.service.Update(id, Running, t.Transferred, "")
	lastPersisted := t.Transferred
	progress := func(transferred int64) error {
		if transferred != t.Size && transferred-lastPersisted < 1024*1024 {
			return nil
		}
		_, progressErr := c.service.Progress(id, transferred)
		if progressErr == nil {
			lastPersisted = transferred
		}
		return progressErr
	}
	copied, sum, err := agenttunnel.RelayFileResult(ctx, source, destination, t.SourcePath, t.DestinationPath, t.Size, t.Checksum, t.Transferred, ctx.Done(), progress)
	if err != nil {
		status := Interrupted
		c.mu.Lock()
		if reason := c.reasons[id]; reason != "" {
			status = reason
		}
		c.mu.Unlock()
		log.Printf("V4 transfer relay stopped: task=%s status=%s error=%v", id, status, err)
		_ = c.mark(t.ID, status)
		return err
	}
	_, err = c.service.FinalizeCopied(id, copied, sum)
	log.Printf("transfer %s: finished: %v", id, err)
	return err
}

func (c *Coordinator) reportCompletion(user hosts.User, id string) {
	if c == nil || c.OnComplete == nil {
		return
	}
	task, err := c.service.Get(context.Background(), id)
	if err != nil || (task.Status != Success && task.Status != Failed && task.Status != Cancelled && task.Status != Interrupted) {
		return
	}
	c.OnComplete(context.Background(), user, task)
}

// InterruptAgent propagates an Agent tunnel disconnect to every active relay
// using that Agent. Explicit user cancellation remains distinct.
func (c *Coordinator) InterruptAgent(agentID string) {
	c.mu.Lock()
	for id, agents := range c.agents {
		if _, ok := agents[agentID]; ok {
			c.reasons[id] = Interrupted
			if stop := c.cancels[id]; stop != nil {
				stop()
			}
		}
	}
	c.mu.Unlock()
}

func awaitOpened(ctx context.Context, channel *agenttunnel.Channel) error {
	if channel == nil {
		return agenttunnel.ErrRelayInterrupted
	}
	// An Agent that never answers must not leave the task running forever.
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	frame, err := channel.Receive(waitCtx)
	if err != nil || frame.Type != "opened" {
		return agenttunnel.ErrRelayInterrupted
	}
	return nil
}
func (c *Coordinator) mark(id string, status Status) error {
	_, err := c.service.Update(id, status, -1, "")
	return err
}
