package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gorilla/websocket"
)

type vmlabVNCHandler struct {
	Service *vmlab.Service
	Audit   audit.Recorder
}

func (h *vmlabVNCHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	user, ok := v8WebSocketUser(request.Context())
	if !ok || h == nil || h.Service == nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	instanceID := vmlabVNCInstanceID(request.URL.Path)
	if instanceID == "" {
		writeAPIError(writer, http.StatusNotFound, "virtual machine VNC console was not found")
		return
	}
	if !sameVMLabConsoleOrigin(request) {
		writeAPIError(writer, http.StatusForbidden, "VM VNC origin is not allowed")
		return
	}
	display, _, err := h.Service.VNCDisplay(request.Context(), user, instanceID)
	if err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, hosts.ErrDenied):
			status = http.StatusForbidden
		case errors.Is(err, vmlab.ErrNotFound):
			status = http.StatusNotFound
		case errors.Is(err, vmlab.ErrConflict):
			status = http.StatusConflict
		}
		writeAPIError(writer, status, "virtual machine VNC display unavailable")
		return
	}
	port, err := parseLoopbackVNCPort(display)
	if err != nil {
		writeAPIError(writer, http.StatusConflict, "virtual machine VNC display is not active")
		return
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "could not connect to local VNC display")
		return
	}
	defer conn.Close()

	upgrader := websocket.Upgrader{ReadBufferSize: 16 << 10, WriteBufferSize: 16 << 10, CheckOrigin: sameVMLabConsoleOrigin, Subprotocols: []string{"binary"}}
	ws, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	audit.RecordBestEffort(request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "vmlab.vnc.open", Target: instanceID, Outcome: "success", Message: "VM VNC session opened"})
	defer audit.RecordBestEffort(context.Background(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "vmlab.vnc.close", Target: instanceID, Outcome: "success", Message: "VM VNC session closed"})

	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 32<<10)
		for {
			n, rerr := conn.Read(buf)
			if n > 0 {
				_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if ws.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}()
	defer func() { _ = conn.Close(); _ = ws.Close(); <-done }()
	for {
		_, data, rerr := ws.ReadMessage()
		if rerr != nil {
			return
		}
		if len(data) == 0 {
			continue
		}
		if _, werr := conn.Write(data); werr != nil {
			return
		}
	}
}

func vmlabVNCInstanceID(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 6 || parts[0] != "ws" || parts[1] != "v8" || parts[2] != "vmlab" || parts[3] != "instances" || parts[5] != "vnc" {
		return ""
	}
	return parts[4]
}

// parseLoopbackVNCPort strictly accepts loopback-only virsh vncdisplay outputs
// (e.g. ":0", "127.0.0.1:0", "localhost:2") and maps display N -> 5900+N.
func parseLoopbackVNCPort(display string) (int, error) {
	display = strings.TrimSpace(display)
	if display == "" {
		return 0, errors.New("empty display")
	}
	host, numStr, ok := strings.Cut(display, ":")
	if !ok {
		return 0, errors.New("invalid display")
	}
	if host != "" && host != "127.0.0.1" && host != "localhost" {
		return 0, errors.New("non-loopback VNC display refused")
	}
	n, err := strconv.Atoi(strings.TrimSpace(numStr))
	if err != nil || n < 0 || n > 999 {
		return 0, errors.New("invalid VNC display number")
	}
	return 5900 + n, nil
}
