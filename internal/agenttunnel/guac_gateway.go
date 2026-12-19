package agenttunnel

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/dapenginfo/server-panel-v4/internal/guac"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
)

// RDPBridge renders RDP sessions in the browser through guacd. guacd is
// handed a one-shot loopback port that the Panel pipes to the session's RDP
// target, so it never learns or dials a browser-chosen address.
type RDPBridge struct {
	Guacd string
	// Dial opens the session's RDP stream (Agent tunnel or SSH).
	Dial func(ctx context.Context, user hosts.User, session remote.Session) (net.Conn, error)
	// TakeCredential returns the session's RDP credential once.
	TakeCredential func(userID, sessionID string) remote.Credential
	// Activate marks the desktop session connected.
	Activate func(userID, sessionID string)
	// Recordings keeps the session's picture when desktop recording is on.
	Recordings *termrec.Store
	// HostName names a host for the recording list.
	HostName func(hostID string) string

	probeOnce sync.Once
	probe     *guac.Probe
}

// Available reports whether guacd answers with RDP support (cached briefly).
func (b *RDPBridge) Available(ctx context.Context) bool {
	if b == nil || b.Guacd == "" {
		return false
	}
	b.probeOnce.Do(func() { b.probe = &guac.Probe{Address: b.Guacd} })
	return b.probe.Available(ctx)
}

func wantsGuacamole(request *http.Request) bool {
	for _, value := range websocket.Subprotocols(request) {
		if value == "guacamole" {
			return true
		}
	}
	return false
}

func (b *RDPBridge) serve(writer http.ResponseWriter, request *http.Request, user hosts.User, username string, session remote.Session) {
	if b == nil || b.Guacd == "" || b.Dial == nil {
		http.Error(writer, "browser RDP is unavailable", http.StatusServiceUnavailable)
		return
	}
	query := request.URL.Query()
	width := boundedInt(query.Get("width"), 640, 3840, 1280)
	height := boundedInt(query.Get("height"), 480, 2160, 720)
	dpi := boundedInt(query.Get("dpi"), 72, 288, 96)
	quality := query.Get("quality")
	upgrader := websocket.Upgrader{ReadBufferSize: 32 << 10, WriteBufferSize: 64 << 10, CheckOrigin: browserOrigin, Subprotocols: []string{"guacamole"}}
	socket, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer socket.Close()
	var writeMu sync.Mutex
	send := func(text string) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = socket.SetWriteDeadline(time.Now().Add(30 * time.Second))
		return socket.WriteMessage(websocket.TextMessage, []byte(text))
	}
	fail := func(code int, message string) {
		_ = send(guac.Encode("error", message, strconv.Itoa(code)))
		writeMu.Lock()
		_ = socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, strconv.Itoa(code)), time.Now().Add(time.Second))
		writeMu.Unlock()
	}
	// The browser tunnel opens once it sees the tunnel id.
	if send(guac.Encode("", uuid.NewString())) != nil {
		return
	}
	credential := remote.Credential{}
	if b.TakeCredential != nil {
		credential = b.TakeCredential(user.ID, session.ID)
	}

	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	dialCtx, dialCancel := context.WithTimeout(ctx, 25*time.Second)
	upstream, err := b.Dial(dialCtx, user, session)
	dialCancel()
	if err != nil {
		log.Printf("browser RDP %s: target: %v", session.HostID, err)
		fail(519, "RDP target unreachable")
		return
	}
	defer upstream.Close()
	// One-shot loopback listener for guacd.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fail(512, "RDP bridge unavailable")
		return
	}
	accepted := make(chan net.Conn, 1)
	go func() {
		defer listener.Close()
		_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(30 * time.Second))
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				close(accepted)
				return
			}
			if tcp, ok := conn.RemoteAddr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
				_ = conn.Close()
				continue
			}
			accepted <- conn
			return
		}
	}()
	defer listener.Close()

	guacd, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", b.Guacd)
	if err != nil {
		log.Printf("browser RDP: guacd: %v", err)
		fail(512, "guacd is not running on the panel server")
		return
	}
	defer guacd.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	reader := guac.NewReader(guacd)
	go func() {
		// guacd connects to the bridge while the handshake is still running.
		select {
		case conn, ok := <-accepted:
			if !ok {
				return
			}
			defer conn.Close()
			pipe(ctx, conn, upstream)
		case <-ctx.Done():
			select {
			case conn, ok := <-accepted:
				if ok && conn != nil {
					_ = conn.Close()
				}
			default:
			}
		}
	}()
	if _, err = guac.Handshake(guacd, reader, guac.RDPSettings{
		Hostname: "127.0.0.1", Port: strconv.Itoa(port),
		Username: credential.Username, Password: credential.Password, Domain: credential.Domain,
		Security: query.Get("security"), Width: width, Height: height, DPI: dpi,
		Timezone: query.Get("timezone"), DisableWallpaper: query.Get("wallpaper") != "1" && quality != "ultra",
		EnableAudio: query.Get("audio") == "1",
		Quality: quality,
	}); err != nil {
		log.Printf("browser RDP %s: handshake: %v", session.HostID, err)
		fail(519, "RDP handshake failed")
		return
	}
	credential = remote.Credential{}
	if b.Activate != nil {
		b.Activate(user.ID, session.ID)
	}
	// What guacd draws is recorded from here on; what the viewer types is not.
	hostName := session.HostID
	if b.HostName != nil {
		if name := b.HostName(session.HostID); name != "" {
			hostName = name
		}
	}
	recorder := b.Recordings.StartDesktop(termrec.Meta{UserID: user.ID, Username: username, HostID: session.HostID, HostName: hostName, Width: width, Height: height})
	defer recorder.Close()
	// Recording runs off the live display hot path so slow disk I/O never
	// stalls frame delivery to the browser.
	asyncRec := newAsyncGuacRecorder(recorder.Write, guacRecordQueueSize)

	done := make(chan struct{})
	readDone := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done); cancel(); _ = guacd.Close(); _ = upstream.Close() }) }
	go func() {
		defer close(readDone)
		defer stop()
		for {
			chunk, readErr := reader.ReadChunk()
			if readErr != nil {
				return
			}
			if send(chunk) != nil {
				return
			}
			asyncRec.Enqueue(chunk)
		}
	}()
	go func() {
		defer stop()
		socket.SetReadLimit(4 << 20)
		_ = socket.SetReadDeadline(time.Now().Add(90 * time.Second))
		socket.SetPongHandler(func(string) error {
			return socket.SetReadDeadline(time.Now().Add(90 * time.Second))
		})
		for {
			_ = socket.SetReadDeadline(time.Now().Add(90 * time.Second))
			kind, data, readErr := socket.ReadMessage()
			if readErr != nil {
				return
			}
			if kind != websocket.TextMessage {
				continue
			}
			text := string(data)
			// Internal instructions (empty opcode) belong to the tunnel:
			// answer pings, never forward them to guacd.
			if strings.HasPrefix(text, "0.,") {
				instructions, parseErr := guac.Parse(text)
				if parseErr != nil {
					return
				}
				for _, item := range instructions {
					if item.Opcode == "" && len(item.Args) > 0 && item.Args[0] == "ping" {
						_ = send(item.Raw)
					} else if item.Opcode != "" {
						if _, writeErr := io.WriteString(guacd, item.Raw); writeErr != nil {
							return
						}
					}
				}
				continue
			}
			if end, scanErr := guac.Scan(data); scanErr != nil || end != len(data) {
				return
			}
			if _, writeErr := guacd.Write(data); writeErr != nil {
				return
			}
		}
	}()
	<-done
	<-readDone
	asyncRec.Close()
}

const guacRecordQueueSize = 128

// asyncGuacRecorder decouples session recording writes from live RDP frame
// delivery. When disk I/O falls behind the bounded queue, excess recording
// chunks are dropped rather than stalling the interactive desktop stream.
type asyncGuacRecorder struct {
	ch   chan string
	done chan struct{}
	once sync.Once
}

func newAsyncGuacRecorder(write func(string), capacity int) *asyncGuacRecorder {
	if capacity <= 0 {
		capacity = guacRecordQueueSize
	}
	r := &asyncGuacRecorder{
		ch:   make(chan string, capacity),
		done: make(chan struct{}),
	}
	go func() {
		defer close(r.done)
		for chunk := range r.ch {
			write(chunk)
		}
	}()
	return r
}

func (r *asyncGuacRecorder) Enqueue(chunk string) bool {
	select {
	case r.ch <- chunk:
		return true
	default:
		return false
	}
}

func (r *asyncGuacRecorder) Close() {
	r.once.Do(func() {
		close(r.ch)
		<-r.done
	})
}

func pipe(ctx context.Context, a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(a, b); done <- struct{}{} }()
	go func() { _, _ = io.Copy(b, a); done <- struct{}{} }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	_ = a.Close()
	_ = b.Close()
}

func boundedInt(value string, low, high, fallback int) int {
	n, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	if n < low {
		return low
	}
	if n > high {
		return high
	}
	return n
}
