//go:build linux

package softwarebroker

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// FileExecutor is the optional file half of the broker. The V8 Agent runs as
// a dedicated non-root account, so its own process cannot write the
// root-owned directories it is allowed to manage (/var/www, /opt/...). The
// broker runs the same file handler as root, bounded by the broker's own
// allowed-roots policy when configured (and always rejecting malformed roots).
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
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || request.Frame.SessionID == "" {
		http.Error(w, "file request is not allowed", http.StatusBadRequest)
		return
	}
	roots, valid := normalizeRelayRoots(request.Roots)
	if !valid {
		http.Error(w, "file request is not allowed", http.StatusBadRequest)
		return
	}
	if len(h.allowedRoots) > 0 && !rootsWithinAllowlist(roots, h.allowedRoots) {
		h.audit(r, "/v1/file", "file", false, "requested roots outside broker allowlist")
		http.Error(w, "file root is outside broker policy", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	flusher, _ := w.(http.Flusher)
	encoder := json.NewEncoder(w)
	executor.HandleFile(roots, request.Frame, func(frame protocol.TunnelFrame) error {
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
	_, ok := normalizeRelayRoots(roots)
	return ok
}

func normalizeRelayRoots(roots []string) ([]string, bool) {
	if len(roots) == 0 || len(roots) > 64 {
		return nil, false
	}
	seen := make(map[string]struct{}, len(roots))
	out := make([]string, 0, len(roots))
	for _, root := range roots {
		if root == "" || strings.ContainsRune(root, 0) || !filepath.IsAbs(root) {
			return nil, false
		}
		for _, segment := range strings.Split(root, "/") {
			if segment == ".." {
				return nil, false
			}
		}
		clean := filepath.Clean(root)
		if !filepath.IsAbs(clean) {
			return nil, false
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out, len(out) > 0
}

func rootsWithinAllowlist(requested, allowlist []string) bool {
	for _, req := range requested {
		allowed := false
		for _, base := range allowlist {
			rel, err := filepath.Rel(base, req)
			if err != nil {
				continue
			}
			if rel == "." || (rel != ".." && !strings.HasPrefix(rel, "../")) {
				allowed = true
				break
			}
		}
		if !allowed {
			return false
		}
	}
	return true
}
