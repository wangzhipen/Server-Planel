package web

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

// taskTriggers starts the AI tasks waiting for a task-center outcome
// (plan A7): any task that failed, and a deployment that finished.
func (s *Server) taskTriggers(event taskcenter.LifecycleEvent) {
	automation := s.services.AIAutomation
	if automation == nil || event.Created {
		return
	}
	// AI runs themselves are tasks too: their outcomes never start another
	// run, so tasks cannot trigger each other in a loop.
	if event.Source == taskcenter.SourceRunbook && event.UserID == "aiops-auto" {
		return
	}
	switch {
	case event.Status == taskcenter.Failed || event.Status == taskcenter.Interrupted:
		message := s.taskMessage(event)
		automation.OnEvent(aiauto.Event{Kind: aiauto.TriggerTaskFailed, Title: message.Title, Text: message.Text, HostID: event.HostID})
		if event.Source == taskcenter.SourceDeployment {
			automation.OnEvent(aiauto.Event{Kind: aiauto.TriggerDeployDone, Title: message.Title, Text: message.Text, HostID: event.HostID})
		}
	case event.Status == taskcenter.Success && event.Source == taskcenter.SourceDeployment:
		message := s.taskMessage(event)
		automation.OnEvent(aiauto.Event{Kind: aiauto.TriggerDeployDone, Title: message.Title, Text: message.Text, HostID: event.HostID})
	}
}

// aiTaskWebhook starts an AI task from a signed request (plan A7):
//
//	POST /hooks/ai/<taskId>
//	X-Panel-Timestamp: <unix seconds>
//	X-Panel-Signature: sha256=<hex HMAC-SHA256 of "<timestamp>.<body>">
//
// Every refusal answers the same, so task ids cannot be probed.
func (s *Server) aiTaskWebhook(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json")
	if request.Method != http.MethodPost {
		writer.Header().Set("Allow", "POST")
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	taskID := strings.Trim(strings.TrimPrefix(request.URL.Path, "/hooks/ai/"), "/")
	automation := s.services.AIAutomation
	if automation == nil || taskID == "" || strings.Contains(taskID, "/") {
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"success":false,"message":"forbidden"}` + "\n"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 64<<10))
	if err != nil {
		http.Error(writer, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	err = automation.Webhook(request.Context(), taskID, request.Header.Get("X-Panel-Timestamp"), request.Header.Get("X-Panel-Signature"), body)
	switch {
	case errors.Is(err, aiauto.ErrWebhookDenied):
		writer.WriteHeader(http.StatusForbidden)
		_, _ = writer.Write([]byte(`{"success":false,"message":"forbidden"}` + "\n"))
	case err != nil:
		log.Printf("AI task webhook %s: %v", taskID, err)
		writer.WriteHeader(http.StatusInternalServerError)
		_, _ = writer.Write([]byte(`{"success":false,"message":"the task did not start"}` + "\n"))
	default:
		writer.WriteHeader(http.StatusAccepted)
		_, _ = writer.Write([]byte(`{"success":true,"started":true}` + "\n"))
	}
}
