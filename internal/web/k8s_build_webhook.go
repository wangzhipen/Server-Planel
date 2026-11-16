package web

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/k8s"
)

// buildWebhook queues a K8s build for a verified push notification (design
// KA2). The signature check is gitdeploy's; unknown sources and bad
// signatures get the same answer so source IDs cannot be probed.
func (s *Server) buildWebhook(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sourceID := strings.Trim(strings.TrimPrefix(request.URL.Path, "/hooks/k8s-build/"), "/")
	if s.services.K8s == nil || sourceID == "" || strings.Contains(sourceID, "/") {
		http.NotFound(writer, request)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 1<<20))
	if err != nil {
		http.Error(writer, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	build, started, err := s.services.K8s.BuildWebhook(request.Context(), sourceID, request.Header.Get, body)
	writer.Header().Set("Content-Type", "application/json")
	switch {
	case errors.Is(err, k8s.ErrDenied):
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"success":false,"message":"forbidden"}` + "\n"))
	case err != nil:
		log.Printf("k8s build webhook %s: %v", sourceID, err)
		writer.WriteHeader(http.StatusServiceUnavailable)
		_, _ = writer.Write([]byte(`{"success":false,"message":"build failed to start"}` + "\n"))
	case !started:
		_, _ = writer.Write([]byte(`{"success":true,"started":false,"message":"ignored: not a push to the build branch"}` + "\n"))
	default:
		_, _ = writer.Write([]byte(`{"success":true,"started":true,"buildId":"` + build.ID + `"}` + "\n"))
	}
}
