package marketrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

type fakeRelay struct {
	mu    sync.Mutex
	sent  map[string]string
	marks map[string]string
}

func (f *fakeRelay) Send(_ context.Context, _ hosts.User, _ hosts.Host, name, localPath string) error {
	data, _ := os.ReadFile(localPath)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent[name] = string(data)
	return nil
}

func (f *fakeRelay) Mark(_ context.Context, _ hosts.User, _ hosts.Host, name string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marks[name] = string(data)
	return nil
}

// Only https URLs on hosts the catalog downloads from are relayed.
func TestRelayURLsAreLimitedToTheCatalog(t *testing.T) {
	got := relayURLs([]string{"https://mirrors.huaweicloud.com/nginx/nginx-1.26.2.tar.gz", "http://mirrors.huaweicloud.com/x", "https://evil.example.com/x", "https://user@nginx.org/x", "https://nginx.org:8443/x", "https://nginx.org/download/nginx-1.26.2.tar.gz"})
	if len(got) != 2 || !strings.HasPrefix(got[0], "https://mirrors.huaweicloud.com/") || !strings.HasPrefix(got[1], "https://nginx.org/") {
		t.Fatalf("allowed: %v", got)
	}
}

// The panel downloads the first source that works and reports its SHA-256.
func TestRelayDownload(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("archive-bytes"))
	}))
	defer server.Close()
	previous := relayClient
	relayClient = server.Client()
	defer func() { relayClient = previous }()
	file, sum, used, err := relayDownload(context.Background(), []string{server.URL + "/missing", server.URL + "/file.tar.gz"}, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file)
	want := sha256.Sum256([]byte("archive-bytes"))
	if sum != hex.EncodeToString(want[:]) || !strings.HasSuffix(used, "/file.tar.gz") {
		t.Fatalf("sum %s used %s", sum, used)
	}
}

// A relay request in the job log is answered: a source outside the catalog
// is refused with a .fail marker the script reads, and a request left open
// before a restart is answered once the log is replayed.
func TestRunnerAnswersRelayRequests(t *testing.T) {
	job := &hostJob{log: "@@STAGE downloading\n@@FETCH job12345-abcdef123456-x.tar.gz https://evil.example.com/x.tar.gz\nreceived\n@@RESULT version=1\n"}
	relay := &fakeRelay{sent: map[string]string{}, marks: map[string]string{}}
	runner := &Runner{Ops: job, Poll: time.Millisecond, Relay: relay}
	task := software.Task{ID: "t1", Operation: "install", Software: "market:redis", Version: "7"}
	logs := func(string, string) error { return nil }
	if _, err := runner.ResumeMarket(context.Background(), hosts.User{ID: "u", Role: "admin"}, hosts.Host{ID: "h"}, task, 0, logs, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if relay.marks["job12345-abcdef123456-x.tar.gz.fail"] == "" {
		t.Fatalf("refused with a marker: %+v", relay.marks)
	}

	// Replayed: the request was answered before the restart (a line follows).
	relay.marks = map[string]string{}
	if _, err := runner.ResumeMarket(context.Background(), hosts.User{ID: "u", Role: "admin"}, hosts.Host{ID: "h"}, task, 3, logs, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(relay.marks) != 0 {
		t.Fatalf("an answered request is not repeated: %+v", relay.marks)
	}
	// Replayed with nothing after it: still open, answered now.
	job.log = "@@STAGE downloading\n@@FETCH job12345-abcdef123456-y.tar.gz https://evil.example.com/y.tar.gz\n"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = runner.ResumeMarket(ctx, hosts.User{ID: "u", Role: "admin"}, hosts.Host{ID: "h"}, task, 2, logs, func(string) error { return nil })
	if relay.marks["job12345-abcdef123456-y.tar.gz.fail"] == "" {
		t.Fatalf("an open request is answered after the replay: %+v", relay.marks)
	}
}
