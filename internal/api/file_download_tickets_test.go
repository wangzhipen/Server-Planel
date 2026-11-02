package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
)

func ticketGateway(h *FileDownloadHandler, user string) *server.Gateway {
	g := server.NewGateway(server.Config{Authenticate: func(context.Context, *http.Request) (server.Principal, error) {
		return server.Principal{ID: user, Role: "member"}, nil
	}, Authorize: func(context.Context, server.Principal, *http.Request) error { return nil }})
	h.RegisterRoutes(g.API())
	return g
}

func ticketCall(t *testing.T, method, url, body string) (int, map[string]any) {
	t.Helper()
	request, _ := http.NewRequest(method, url, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(response.Body).Decode(&out)
	return response.StatusCode, out
}

func waitForTicket(t *testing.T, url, want string) map[string]any {
	t.Helper()
	for i := 0; i < 200; i++ {
		if _, out := ticketCall(t, http.MethodGet, url, ""); out["state"] == want {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("ticket never reached %s", want)
	return nil
}

func stagingEmpty(t *testing.T, root string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if entries, _ := os.ReadDir(root); len(entries) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("staged file left behind")
}

func ticketHandler(t *testing.T, download FileDownloadFunc) (*FileDownloadHandler, string) {
	t.Helper()
	root := t.TempDir()
	if !downloadSpaceAvailable(root) {
		t.Skip("staging safety budget unavailable")
	}
	h := NewFileDownloadHandler(download)
	h.TempDir = root
	return h, root
}

func TestDownloadTicketShowsProgressThenServesAndFreesTheFile(t *testing.T) {
	body := []byte("the file")
	sum := sha256.Sum256(body)
	proceed := make(chan struct{})
	h, root := ticketHandler(t, func(_ context.Context, actor hosts.User, host, remote, destination string) (int64, string, error) {
		if actor.ID != "member" || host != "h1" || remote != "/a/report.txt" {
			t.Error("target or actor lost")
		}
		_ = os.WriteFile(destination, body[:3], 0o600)
		<-proceed
		_ = os.WriteFile(destination, body, 0o600)
		return int64(len(body)), hex.EncodeToString(sum[:]), nil
	})
	s := httptest.NewServer(ticketGateway(h, "member"))
	defer s.Close()
	base := s.URL + "/api/v8/hosts/h1/files/download/tickets"
	status, out := ticketCall(t, http.MethodPost, base, `{"path":"/a/report.txt"}`)
	if status != 200 {
		t.Fatalf("create: %d %v", status, out)
	}
	url := base + "/" + out["ticket"].(string)
	for i := 0; i < 200; i++ {
		if _, now := ticketCall(t, http.MethodGet, url, ""); now["received"] == float64(3) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status, _ := ticketCall(t, http.MethodGet, url+"/content", ""); status != http.StatusConflict {
		t.Fatalf("content before ready: %d", status)
	}
	close(proceed)
	if ready := waitForTicket(t, url, "ready"); ready["size"] != float64(len(body)) {
		t.Fatalf("ready: %v", ready)
	}
	// Twice: a broken transfer can ask again without preparing again.
	for range 2 {
		response, err := http.Get(url + "/content")
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if string(got) != string(body) || response.Header.Get("X-Content-SHA256") != hex.EncodeToString(sum[:]) {
			t.Fatalf("content %q headers %v", got, response.Header)
		}
	}
	if status, _ := ticketCall(t, http.MethodDelete, url, ""); status != 200 {
		t.Fatalf("delete: %d", status)
	}
	stagingEmpty(t, root)
	if status, _ := ticketCall(t, http.MethodGet, url, ""); status != http.StatusNotFound {
		t.Fatalf("after delete: %d", status)
	}
	if len(h.slots) != 0 {
		t.Fatal("slot not released")
	}
}

func TestDownloadTicketCancelStopsPreparationAndFreesTheSlot(t *testing.T) {
	stopped := make(chan struct{})
	h, root := ticketHandler(t, func(ctx context.Context, _ hosts.User, _, _, _ string) (int64, string, error) {
		<-ctx.Done()
		close(stopped)
		return 0, "", ctx.Err()
	})
	s := httptest.NewServer(ticketGateway(h, "member"))
	defer s.Close()
	base := s.URL + "/api/v8/hosts/h1/files/download/tickets"
	_, out := ticketCall(t, http.MethodPost, base, `{"path":"/a"}`)
	ticketCall(t, http.MethodDelete, base+"/"+out["ticket"].(string), "")
	<-stopped
	stagingEmpty(t, root)
	for i := 0; i < 200 && len(h.slots) != 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if len(h.slots) != 0 {
		t.Fatal("slot not released")
	}
}

func TestDownloadTicketNobodyAsksAboutIsCancelled(t *testing.T) {
	lease, check := downloadTicketLease, downloadTicketLeaseCheck
	downloadTicketLease, downloadTicketLeaseCheck = 20*time.Millisecond, 5*time.Millisecond
	defer func() { downloadTicketLease, downloadTicketLeaseCheck = lease, check }()
	stopped := make(chan struct{})
	h, root := ticketHandler(t, func(ctx context.Context, _ hosts.User, _, _, _ string) (int64, string, error) {
		<-ctx.Done()
		close(stopped)
		return 0, "", ctx.Err()
	})
	s := httptest.NewServer(ticketGateway(h, "member"))
	defer s.Close()
	base := s.URL + "/api/v8/hosts/h1/files/download/tickets"
	_, out := ticketCall(t, http.MethodPost, base, `{"path":"/a"}`)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("abandoned download kept running")
	}
	stagingEmpty(t, root)
	if status, _ := ticketCall(t, http.MethodGet, base+"/"+out["ticket"].(string), ""); status != http.StatusNotFound {
		t.Fatalf("after lease: %d", status)
	}
}

func TestDownloadTicketReportsFailureAndDeniedAccess(t *testing.T) {
	h, _ := ticketHandler(t, func(context.Context, hosts.User, string, string, string) (int64, string, error) {
		return 0, "", hosts.ErrDenied
	})
	s := httptest.NewServer(ticketGateway(h, "member"))
	defer s.Close()
	base := s.URL + "/api/v8/hosts/h1/files/download/tickets"
	_, out := ticketCall(t, http.MethodPost, base, `{"path":"/a"}`)
	failed := waitForTicket(t, base+"/"+out["ticket"].(string), "failed")
	if failed["status"] != float64(http.StatusForbidden) {
		t.Fatalf("failed: %v", failed)
	}
}

func TestDownloadTicketBelongsToItsUserAndHost(t *testing.T) {
	h, _ := ticketHandler(t, func(context.Context, hosts.User, string, string, string) (int64, string, error) {
		return 0, "", io.EOF
	})
	owner := httptest.NewServer(ticketGateway(h, "member"))
	defer owner.Close()
	other := httptest.NewServer(ticketGateway(h, "someone-else"))
	defer other.Close()
	_, out := ticketCall(t, http.MethodPost, owner.URL+"/api/v8/hosts/h1/files/download/tickets", `{"path":"/a"}`)
	id := out["ticket"].(string)
	if status, _ := ticketCall(t, http.MethodGet, other.URL+"/api/v8/hosts/h1/files/download/tickets/"+id, ""); status != http.StatusNotFound {
		t.Fatalf("other user: %d", status)
	}
	if status, _ := ticketCall(t, http.MethodGet, owner.URL+"/api/v8/hosts/h2/files/download/tickets/"+id, ""); status != http.StatusNotFound {
		t.Fatalf("other host: %d", status)
	}
}

func TestDownloadTicketNeedsAPath(t *testing.T) {
	h, _ := ticketHandler(t, nil)
	s := httptest.NewServer(ticketGateway(h, "member"))
	defer s.Close()
	if status, _ := ticketCall(t, http.MethodPost, s.URL+"/api/v8/hosts/h1/files/download/tickets", `{}`); status != http.StatusBadRequest {
		t.Fatalf("status %d", status)
	}
	if len(h.slots) != 0 {
		t.Fatal("slot taken")
	}
}
