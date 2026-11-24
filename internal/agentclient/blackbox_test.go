package agentclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
)

func TestBlackboxCheckInUploadsAndTakesRequests(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	recorder := &blackbox.Recorder{Dir: t.TempDir(), Interval: 1, Now: func() time.Time { return now }}
	t.Cleanup(recorder.Close)
	for i := 0; i < 90; i++ {
		row := make([]float64, blackbox.Columns)
		row[blackbox.ColTime], row[blackbox.ColCPU] = float64(now.Add(time.Duration(i-90)*time.Second).Unix()), 30
		if err := recorder.Record(row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := recorder.Seal(blackbox.ReasonManual, "", now.Add(-2*time.Minute), now); err != nil {
		t.Fatal(err)
	}
	var received []protocol.BlackboxRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agent/v8/blackbox" {
			http.NotFound(w, r)
			return
		}
		var payload protocol.BlackboxRequest
		_ = json.NewDecoder(r.Body).Decode(&payload)
		received = append(received, payload)
		response := protocol.BlackboxResponse{Success: true, Stored: len(payload.Segment) > 0}
		if len(received) == 1 {
			response.Requests = []protocol.BlackboxSealRequest{{Reason: blackbox.ReasonAlert, Detail: "CPU high", At: now.Format(time.RFC3339)}, {Reason: "nope", At: now.Format(time.RFC3339)}}
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	config := Config{PanelURL: server.URL, AgentID: "agent", HostID: "host", Credential: "credential", AgentVersion: "0.1"}
	checkInBlackbox(context.Background(), config, recorder)
	if len(received) != 1 || len(received[0].Segment) == 0 || received[0].Sealed != 1 || received[0].HostID != "host" {
		t.Fatalf("first check-in = %+v", received)
	}
	var segment blackbox.Segment
	if err := json.Unmarshal(received[0].Segment, &segment); err != nil || len(segment.Points) != 90 {
		t.Fatalf("segment = %d points, %v", len(segment.Points), err)
	}
	if len(recorder.Sealed()) != 0 || recorder.Pending() != 1 {
		t.Fatalf("after check-in: sealed %v, pending %d", recorder.Sealed(), recorder.Pending())
	}
	checkInBlackbox(context.Background(), config, recorder)
	if len(received) != 2 || len(received[1].Segment) != 0 || received[1].Pending != 1 {
		t.Fatalf("second check-in = %+v", received[1])
	}
}
