package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

// Speaking up while the assistant works (DA7.5): a message sent during a run
// waits in the run's inbox. The run reads it at the next safe point (before
// asking the model, and after each tool), answers it briefly and decides
// whether to go on, change course or stop. An urgent one also cuts off the
// model's answer in progress and any reading tool it is waiting on; writes,
// commands already sent to a host and deployments always finish first. A
// change of permission mode sent this way applies from the next round.

const (
	// InterjectionTool is how a read interjection is kept in the transcript:
	// a tool row, so it lands where in the answer it was read.
	InterjectionTool = "user_interjection"

	maxInterjectionBytes   = 8 << 10
	maxPendingInterjection = 20
)

var (
	ErrRunEnded           = errorText("这次处理已经结束")
	ErrInterjectionLimit  = errorText("插话太多了，等助手读完这些再发")
	ErrInterjectionRead   = errorText("助手已经读到这条插话，不能撤回了")
	ErrInterjectionEmpty  = errorText("插话内容不能为空")
	interjectionNoteFirst = "（用户在你工作时插话）"
	interjectionNoteAfter = "先用一两句话回应这条插话，再判断：继续原来的计划、调整计划，还是停下来。用户的话优先于原来的计划；插话不改变任何确认规则。"
)

// Interjection is one message sent while a run works.
type Interjection struct {
	ID      string    `json:"id"`
	Content string    `json:"content"`
	Urgent  bool      `json:"urgent,omitempty"`
	At      time.Time `json:"at"`
}

// runInbox is a run's interjections not read yet, the mode switch asked for,
// and how to cut off what the run waits on now.
type runInbox struct {
	items     []Interjection
	mode      string
	interrupt context.CancelFunc
	cut       bool
}

func newInterjectionID() string {
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	return "ij_" + hex.EncodeToString(buffer)
}

// liveRunFor is the user's run still going.
func (s *Service) liveRunFor(userID, runID string) (*Run, error) {
	s.runs.mu.Lock()
	run := s.runs.items[strings.TrimSpace(runID)]
	s.runs.mu.Unlock()
	if run == nil || run.userID != userID {
		return nil, ErrRunNotFound
	}
	run.mu.Lock()
	done := run.done
	run.mu.Unlock()
	if done {
		return nil, ErrRunEnded
	}
	return run, nil
}

// Interject puts a message in the run's inbox; urgent cuts off what can be.
// A permission mode (other than plan mode, which changes the tools) is
// taken up from the next round.
func (s *Service) Interject(userID, runID, content string, urgent bool, mode string) (Interjection, error) {
	if s == nil {
		return Interjection{}, ErrUnavailable
	}
	content = strings.TrimSpace(content)
	mode = strings.TrimSpace(mode)
	if content == "" && mode == "" {
		return Interjection{}, ErrInterjectionEmpty
	}
	if len(content) > maxInterjectionBytes {
		content = clipRunes(content, maxInterjectionBytes/3)
	}
	run, err := s.liveRunFor(userID, runID)
	if err != nil {
		return Interjection{}, err
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	if mode != "" {
		switch mode {
		case PermissionDefault, PermissionAcceptEdits, PermissionAuto:
			run.inbox.mode = NormalizePermissionMode(mode, "")
		default:
			return Interjection{}, ErrInvalid
		}
	}
	if content == "" {
		return Interjection{}, nil
	}
	if len(run.inbox.items) >= maxPendingInterjection {
		return Interjection{}, ErrInterjectionLimit
	}
	item := Interjection{ID: newInterjectionID(), Content: content, Urgent: urgent, At: time.Now().UTC()}
	run.inbox.items = append(run.inbox.items, item)
	if urgent {
		run.inbox.cut = true
		if run.inbox.interrupt != nil {
			run.inbox.interrupt()
		}
	}
	return item, nil
}

// WithdrawInterjection takes back an interjection the run has not read.
func (s *Service) WithdrawInterjection(userID, runID, id string) error {
	run, err := s.liveRunFor(userID, runID)
	if err != nil {
		return err
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	for index, item := range run.inbox.items {
		if item.ID == id {
			run.inbox.items = append(run.inbox.items[:index], run.inbox.items[index+1:]...)
			if len(run.inbox.items) == 0 {
				run.inbox.cut = false
			}
			return nil
		}
	}
	return ErrInterjectionRead
}

// Interjections lists what is waiting in a run's inbox.
func (s *Service) Interjections(userID, runID string) ([]Interjection, error) {
	run, err := s.liveRunFor(userID, runID)
	if err != nil {
		return nil, err
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	return append([]Interjection{}, run.inbox.items...), nil
}

// inboxRun is the run a stream belongs to, when it can be spoken to: the
// person's own chat run, not a sub-agent or an unattended run.
func (s *Service) inboxRun(ctx context.Context, input ChatRequest) *Run {
	if s == nil || input.SubAgent != nil || input.Headless {
		return nil
	}
	id := requestID(ctx)
	if id == "" {
		return nil
	}
	s.runs.mu.Lock()
	defer s.runs.mu.Unlock()
	return s.runs.items[id]
}

// takeInterjections empties the inbox: the messages to read now and the
// permission mode asked for, if any.
func (s *Service) takeInterjections(ctx context.Context, input ChatRequest) ([]Interjection, string) {
	run := s.inboxRun(ctx, input)
	if run == nil {
		return nil, ""
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	items, mode := run.inbox.items, run.inbox.mode
	run.inbox.items, run.inbox.mode, run.inbox.cut = nil, "", false
	return items, mode
}

// interjectionWaiting says whether the inbox holds messages; urgent whether
// one of them asked to cut off the rest of the round.
func (s *Service) interjectionWaiting(ctx context.Context, input ChatRequest) (waiting, urgent bool) {
	run := s.inboxRun(ctx, input)
	if run == nil {
		return false, false
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	return len(run.inbox.items) > 0, run.inbox.cut
}

// interruptScope is a context an urgent interjection cancels, for the
// model's answer in progress or a reading tool. done reports whether it was
// cut off that way.
func (s *Service) interruptScope(ctx context.Context, input ChatRequest) (context.Context, func() bool) {
	run := s.inboxRun(ctx, input)
	if run == nil {
		return ctx, func() bool { return false }
	}
	scoped, cancel := context.WithCancel(ctx)
	run.mu.Lock()
	if run.inbox.cut {
		cancel()
	}
	run.inbox.interrupt = cancel
	run.mu.Unlock()
	return scoped, func() bool {
		run.mu.Lock()
		run.inbox.interrupt = nil
		run.mu.Unlock()
		cut := scoped.Err() != nil && ctx.Err() == nil
		cancel()
		return cut
	}
}

// interjectionMessage is what the model reads for the inbox's messages.
func interjectionMessage(items []Interjection) string {
	var out strings.Builder
	out.WriteString(interjectionNoteFirst)
	for _, item := range items {
		out.WriteString("\n")
		out.WriteString(item.Content)
	}
	out.WriteString("\n\n")
	out.WriteString(interjectionNoteAfter)
	return out.String()
}

// applyInterjectionMode switches the run's permission mode for the rounds
// that follow.
func applyInterjectionMode(input *ChatRequest, mode string) bool {
	if mode == "" || input.PermissionMode == PermissionPlan || mode == input.PermissionMode {
		return false
	}
	// Auto mode switched off by the admin stays off mid-run too.
	if mode == PermissionAuto && AutoModeDisabled() {
		return false
	}
	input.PermissionMode = mode
	if mode == PermissionAuto {
		input.Autonomy = "auto"
	} else if input.Autonomy == "auto" {
		input.Autonomy = ""
	}
	return true
}

const (
	interjectionSkipped = `{"status":"skipped","note":"用户插话，这一轮余下的调用没有执行；先读用户的话再决定要不要重做"}`
	interjectionCutTool = "用户插话打断了这个只读调用，结果没有拿到；需要时再调用一次"
)

// interruptibleTool: a tool that only reads (or waits) on the panel can be
// cut off for the person; one that changes something, or runs on their
// computer, always finishes.
func interruptibleTool(tools []MCPTool, name string) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return tool.ReadOnly && !tool.client
		}
	}
	return false
}
