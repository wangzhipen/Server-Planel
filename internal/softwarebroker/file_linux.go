//go:build linux

package softwarebroker

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// FileExecutor is the optional file half of the broker. The V8 Agent runs as
// a dedicated non-root account, so its own process cannot write the
// root-owned directories it is allowed to manage (/var/www, /opt/...). The
// broker runs the same file handler as root, still bounded by the Agent's
// allowed roots; the Agent can already open a root terminal here, so this
// adds no privilege the peer does not hold.
type FileExecutor interface {
	HandleFile(roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error)
}

// maxFileRequestBytes bounds one forwarded frame: an upload chunk plus JSON.
const maxFileRequestBytes = 4 << 20

func (h *handler) serveFile(w http.ResponseWriter, r *http.Request) {
	executor, ok := h.executor.(FileExecutor)
	if !ok {
		http.NotFound(w, r)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxFileRequestBytes))
	decoder.DisallowUnknownFields()
	var request fileRelayRequest
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || !validRelayRoots(request.Roots) || request.Frame.SessionID == "" {
		http.Error(w, "file request is not allowed", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	flusher, _ := w.(http.Flusher)
	encoder := json.NewEncoder(w)
	executor.HandleFile(request.Roots, request.Frame, func(frame protocol.TunnelFrame) error {
		if err := encoder.Encode(frame); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
}

func validRelayRoots(roots []string) bool {
	if len(roots) == 0 || len(roots) > 64 {
		return false
	}
	for _, root := range roots {
		if root == "" || !filepath.IsAbs(root) {
			return false
		}
	}
	return true
}
