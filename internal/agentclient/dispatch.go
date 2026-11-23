package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
)

// maxTunnelFrame is the panel's read limit for one frame. A larger one breaks
// the whole tunnel, so a reply must never reach it.
const maxTunnelFrame = 1 << 20

// maxConcurrentOperations bounds the commands and inventory reads one Agent
// runs at once; further requests wait their turn off the tunnel read loop.
const maxConcurrentOperations = 16

// fileQueueDepth bounds the frames waiting in one file session. The panel
// waits for each reply, so a full queue means a broken peer.
const fileQueueDepth = 64

var operationSlots = make(chan struct{}, maxConcurrentOperations)

type opSession struct {
	ctx    context.Context
	cancel context.CancelFunc
}

type fileQueue struct {
	frames chan protocol.TunnelFrame
	done   chan struct{}
}

// Dispatch is Handle for the tunnel read loop. Work that can take long runs
// off the loop, so a long command or a large directory listing never holds up
// terminal input, remote desktop data or the close frame that cancels it.
// One file session stays strictly ordered: upload chunks depend on it.
func (o *Operations) Dispatch(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	if parent == nil {
		parent = context.Background()
	}
	send = trackRequests(frame, send)
	send = noteCommand(frame, send)
	if frame.Type != "data" {
		o.Handle(parent, frame, send)
		return
	}
	switch frame.Purpose {
	case string(protocolPurposeOperations), string(protocolPurposeInventory):
		// Requests over the limit wait their turn (as documented above)
		// instead of failing: monitoring, AI and page loads arrive in bursts.
		go func() {
			select {
			case operationSlots <- struct{}{}:
				defer func() { <-operationSlots }()
			case <-parent.Done():
				return
			}
			o.Handle(parent, frame, send)
		}()
		return
	}
	if o.enqueueFile(parent, frame, send) {
		return
	}
	o.Handle(parent, frame, send)
}

func (o *Operations) enqueueFile(parent context.Context, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool {
	o.mu.Lock()
	if _, ok := o.fileSessions[frame.SessionID]; !ok {
		o.mu.Unlock()
		return false
	}
	queue := o.fileQueues[frame.SessionID]
	if queue == nil {
		queue = &fileQueue{frames: make(chan protocol.TunnelFrame, fileQueueDepth), done: make(chan struct{})}
		o.fileQueues[frame.SessionID] = queue
		go o.runFileQueue(parent, queue, send)
	}
	o.mu.Unlock()
	select {
	case queue.frames <- frame:
	default:
		_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Purpose: frame.Purpose, Error: "file session is overloaded"})
	}
	return true
}

func (o *Operations) runFileQueue(parent context.Context, queue *fileQueue, send func(protocol.TunnelFrame) error) {
	for {
		select {
		case frame := <-queue.frames:
			o.Handle(parent, frame, send)
		case <-queue.done:
			return
		case <-parent.Done():
			return
		}
	}
}

func (o *Operations) startOperationSession(parent context.Context, id string) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	session := &opSession{ctx: ctx, cancel: cancel}
	o.mu.Lock()
	previous := o.opSessions[id]
	o.opSessions[id] = session
	o.mu.Unlock()
	if previous != nil {
		previous.cancel()
	}
	// A dropped tunnel never sends the close frame.
	context.AfterFunc(ctx, func() {
		o.mu.Lock()
		if o.opSessions[id] == session {
			delete(o.opSessions, id)
		}
		o.mu.Unlock()
	})
}

// operationContext is cancelled when the panel closes the session.
func (o *Operations) operationContext(id string) context.Context {
	o.mu.Lock()
	defer o.mu.Unlock()
	if session := o.opSessions[id]; session != nil {
		return session.ctx
	}
	return context.Background()
}

// runRootExec runs a command as root through the broker. An Agent that is
// itself root runs it directly. Without a broker the command runs as the
// Agent account and the reply says so. tooOld means the broker has no exec
// endpoint and nothing ran.
func runRootExec(ctx context.Context, request protocol.OperationRequest) (protocol.OperationResponse, bool) {
	if !softwarebroker.ValidateExecEnv(request.Env) {
		return protocol.OperationResponse{Error: "exec environment variables are not allowed", ExitCode: -1}, false
	}
	local := func(identity string) protocol.OperationResponse {
		output, code, err := runShellCommandWithEnv(ctx, request.Command, request.Env, request.TimeoutSeconds)
		response := protocol.OperationResponse{Success: err == nil, Output: output, ExitCode: code, Identity: identity}
		if err != nil {
			response.Error = err.Error()
		}
		return response
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		return local("root"), false
	}
	seconds := request.TimeoutSeconds
	if seconds <= 0 {
		seconds = 60
	}
	response, err := softwarebroker.RequestExecWithEnv(ctx, softwarebroker.SocketPath, request.Command, request.Env, seconds)
	switch {
	case errors.Is(err, softwarebroker.ErrBrokerTooOld):
		return protocol.OperationResponse{}, true
	case errors.Is(err, softwarebroker.ErrNoBroker):
		return local("agent"), false
	case err != nil:
		return protocol.OperationResponse{Error: err.Error(), ExitCode: -1}, false
	}
	return response, false
}

// fitExecResponse encodes an exec reply so it fits in one tunnel frame.
// Output that encodes larger than it reads (control characters, binary) is
// cut until it fits, keeping the start.
func fitExecResponse(response protocol.OperationResponse) []byte {
	const room = maxTunnelFrame - 4096
	raw, _ := json.Marshal(response)
	for len(raw) > room && response.Output != "" {
		cut := len(response.Output) / 2
		for cut > 0 && !utf8.RuneStart(response.Output[cut]) {
			cut--
		}
		response.Output = response.Output[:cut] + "\n... output truncated ...\n"
		raw, _ = json.Marshal(response)
	}
	return raw
}
