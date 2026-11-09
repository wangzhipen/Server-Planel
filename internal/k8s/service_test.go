package k8s

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/gorilla/websocket"
)

// fakeAPI is a tiny API server: one namespace with one pod and a Secret.
type fakeAPI struct {
	mu        sync.Mutex
	users     []string
	watches   int
	expireRV  bool
	listCalls int
	applied   []map[string]any
	// kubectlOwnsReplicas makes applies without force conflict.
	kubectlOwnsReplicas bool
	// memory, when set, stores every other object (see memory_test.go).
	memory *memoryStore
	// warnings is the cluster-wide event list (see event_alerts_test.go).
	warnings []map[string]any
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer sa-token" {
		http.Error(w, `{"message":"unauthorized"}`, 401)
		return
	}
	f.mu.Lock()
	if user := r.Header.Get("Impersonate-User"); user != "" {
		f.users = append(f.users, user+"|"+strings.Join(r.Header.Values("Impersonate-Group"), ","))
	}
	f.mu.Unlock()
	readonly := r.Header.Get("Impersonate-Group") == GroupReadOnly
	switch {
	case r.URL.Path == "/version":
		fmt.Fprint(w, `{"gitVersion":"v1.34.2+k3s1"}`)
	case r.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
		var review struct {
			Spec struct {
				ResourceAttributes struct{ Resource string } `json:"resourceAttributes"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&review)
		allowed := !(readonly && review.Spec.ResourceAttributes.Resource == "secrets")
		fmt.Fprintf(w, `{"status":{"allowed":%v}}`, allowed)
	case r.URL.Path == "/api/v1/namespaces/default/secrets/db":
		if readonly {
			http.Error(w, `{"message":"secrets \"db\" is forbidden"}`, 403)
			return
		}
		fmt.Fprint(w, `{"metadata":{"name":"db","namespace":"default"},"data":{"password":"czNjcjN0"}}`)
	case r.URL.Path == "/api/v1/namespaces/default/pods" && r.URL.Query().Get("watch") == "1":
		f.mu.Lock()
		f.watches++
		expire := f.expireRV && r.URL.Query().Get("resourceVersion") == "10"
		f.mu.Unlock()
		if expire {
			fmt.Fprint(w, `{"type":"ERROR","object":{"code":410,"message":"too old"}}`+"\n")
			return
		}
		w.(http.Flusher).Flush()
		fmt.Fprint(w, `{"type":"ADDED","object":{"metadata":{"name":"web-2","namespace":"default","uid":"u2","resourceVersion":"11"},"spec":{"containers":[{"name":"c","env":[{"name":"DB_PASSWORD","value":"s3cr3t"}]}]}}}`+"\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	case r.URL.Path == "/api/v1/namespaces/default/pods":
		f.mu.Lock()
		f.listCalls++
		f.mu.Unlock()
		fmt.Fprint(w, `{"metadata":{"resourceVersion":"10"},"items":[{"metadata":{"name":"web-1","namespace":"default","uid":"u1","labels":{"app":"web"}},"spec":{"containers":[{"name":"c","env":[{"name":"DB_PASSWORD","value":"s3cr3t"}]}]},"status":{"phase":"Running"}}]}`)
	case r.URL.Path == "/api/v1/namespaces/default/pods/web-1/exec":
		if readonly || r.URL.Query()["command"][0] != "/bin/sh" {
			http.Error(w, `{"message":"forbidden"}`, 403)
			return
		}
		upgrader := websocket.Upgrader{Subprotocols: []string{"v4.channel.k8s.io"}}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			switch data[0] {
			case 0: // stdin: echo, and end on "exit"
				if string(data[1:]) == "exit\r" {
					_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{3}, []byte(`{"status":"Failure","reason":"NonZeroExitCode","details":{"causes":[{"reason":"ExitCode","message":"3"}]}}`)...))
					return
				}
				_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{1}, data[1:]...))
			case 4: // resize
				_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{2}, []byte("resized:"+string(data[1:]))...))
			}
		}
	case r.URL.Path == "/apis/apps/v1/namespaces/default/deployments/web" && r.Method == "PATCH":
		merge := r.Header.Get("Content-Type") == "application/strategic-merge-patch+json"
		if (!merge && r.Header.Get("Content-Type") != "application/apply-patch+yaml") || r.URL.Query().Get("fieldManager") != FieldManager {
			http.Error(w, `{"message":"not an apply"}`, 400)
			return
		}
		if readonly {
			http.Error(w, `{"message":"forbidden"}`, 403)
			return
		}
		var object map[string]any
		_ = json.NewDecoder(r.Body).Decode(&object)
		f.mu.Lock()
		owned := f.kubectlOwnsReplicas
		if r.URL.Query().Get("dryRun") == "" {
			f.applied = append(f.applied, object)
		}
		f.mu.Unlock()
		if owned && !merge && r.URL.Query().Get("force") != "true" {
			http.Error(w, `{"message":"Apply failed with 1 conflict: conflict with \"kubectl-edit\" using apps/v1:\n- .spec.replicas","reason":"Conflict"}`, 409)
			return
		}
		object["status"] = map[string]any{"readyReplicas": 1}
		_ = json.NewEncoder(w).Encode(object)
	case r.URL.Path == "/apis/apps/v1/namespaces/default/deployments/web":
		fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"default","resourceVersion":"5"},"spec":{"replicas":3,"template":{"spec":{"containers":[{"name":"web","image":"nginx:1.25"}]}}}}`)
	case r.URL.Path == "/apis/autoscaling/v2/namespaces/default/horizontalpodautoscalers":
		fmt.Fprint(w, `{"items":[]}`)
	case r.URL.Path == "/api/v1/events":
		f.mu.Lock()
		json.NewEncoder(w).Encode(map[string]any{"items": f.warnings})
		f.mu.Unlock()
	case strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/default/events"):
		fmt.Fprint(w, `{"items":[]}`)
	default:
		if f.memory != nil {
			f.memory.serve(w, r)
			return
		}
		http.Error(w, `{"message":"not found"}`, 404)
	}
}

func newTestService(t *testing.T) (*Service, *fakeAPI, Cluster) {
	t.Helper()
	api := &fakeAPI{}
	server := httptest.NewTLSServer(api)
	t.Cleanup(server.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	db, err := migration.Open(filepath.Join(t.TempDir(), "k8s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := EnsureSchema(context.Background(), db.Database()); err != nil {
		t.Fatal(err)
	}
	target := strings.TrimPrefix(server.URL, "https://")
	var dialed []string
	service := &Service{
		Store: Store{DB: db.Database()},
		Hosts: allowAll{},
		DialAgent: func(ctx context.Context, hostID, address string, lan bool) (net.Conn, error) {
			if hostID != "node-1" || address != target || lan {
				return nil, fmt.Errorf("unexpected dial %s %s %v", hostID, address, lan)
			}
			dialed = append(dialed, address)
			return (&net.Dialer{}).DialContext(ctx, "tcp", address)
		},
		Seal: func(v string) (string, error) { return "sealed:" + v, nil },
		Open: func(v string) (string, error) { return strings.TrimPrefix(v, "sealed:"), nil },
		UserName: func(_ context.Context, id string) string {
			return map[string]string{"u-admin": "alice", "u-ro": "bob"}[id]
		},
	}
	cluster, err := service.register(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, Cluster{ID: "c1", Name: "lab", Mode: "agent", HostID: "node-1", Server: server.URL, CA: string(ca), CreatedAt: time.Now()}, "sa-token")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.drop("c1") })
	if len(dialed) == 0 {
		t.Fatal("agent clusters must be reached through the Agent")
	}
	return service, api, cluster
}

type allowAll struct{}

func (allowAll) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	return hosts.Host{ID: id, OS: "linux"}, nil
}

func TestServiceRegistersAndReadsAsTheUser(t *testing.T) {
	service, api, cluster := newTestService(t)
	if cluster.Version != "v1.34.2+k3s1" || cluster.Platform != "K3s" || cluster.Status != StatusOnline {
		t.Fatalf("cluster=%+v", cluster)
	}
	var stored string
	_ = service.Store.DB.QueryRow(`SELECT secret FROM k8s_clusters WHERE id='c1'`).Scan(&stored)
	if stored != "sealed:sa-token" {
		t.Fatalf("token stored as %q", stored)
	}
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	reader := hosts.User{ID: "u-ro", Role: RoleReadOnly}
	pods, err := service.List(context.Background(), reader, "c1", "pods", ListOptions{Namespace: "default"})
	if err != nil || len(pods.Items) != 1 {
		t.Fatalf("pods=%+v err=%v", pods, err)
	}
	data, _ := json.Marshal(pods)
	if strings.Contains(string(data), "s3cr3t") {
		t.Fatalf("list leaked a secret: %s", data)
	}
	if _, err := service.Get(context.Background(), reader, "c1", "secrets", "default", "db"); !errors.Is(err, ErrDenied) {
		t.Fatalf("readonly secret read err=%v", err)
	}
	detail, err := service.Get(context.Background(), admin, "c1", "secrets", "default", "db")
	if err != nil || strings.Contains(detail.YAML, "czNjcjN0") || !strings.Contains(detail.YAML, Hidden) {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	api.mu.Lock()
	users := strings.Join(api.users, ";")
	api.mu.Unlock()
	if !strings.Contains(users, "sp:bob|sp:readonly") || !strings.Contains(users, "sp:alice|sp:admin") {
		t.Fatalf("impersonated identities: %s", users)
	}
	// Non-admins cannot see imported clusters (no project grants yet).
	imported := Cluster{ID: "c2", Name: "ext", Mode: "direct", Server: "https://10.0.0.9:6443", CreatedAt: time.Now()}
	if err := service.Store.Save(context.Background(), imported, "sealed:x"); err != nil {
		t.Fatal(err)
	}
	if list, _ := service.Clusters(context.Background(), reader); len(list) != 1 || list[0].ID != "c1" {
		t.Fatalf("reader sees %v", list)
	}
	if _, err := service.List(context.Background(), reader, "c2", "pods", ListOptions{}); !errors.Is(err, ErrDenied) {
		t.Fatalf("reader on an imported cluster: %v", err)
	}
}

func TestWatchHubSharesOneWatchAndRelists(t *testing.T) {
	service, api, _ := newTestService(t)
	api.expireRV = true
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	first, cancelFirst, err := service.Subscribe(context.Background(), admin, "c1", "pods", "default")
	if err != nil {
		t.Fatal(err)
	}
	next := func(events <-chan Event) Event {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatal("closed")
			}
			return event
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
		return Event{}
	}
	if event := next(first); event.Type != "RESET" || len(event.Items) != 1 {
		t.Fatalf("first event %+v", event)
	}
	// The expired version makes the hub list again before it watches.
	if event := next(first); event.Type != "RESET" {
		t.Fatalf("expected a relist, got %+v", event)
	}
	api.mu.Lock()
	api.expireRV = false
	api.mu.Unlock()
	second, cancelSecond, err := service.Subscribe(context.Background(), admin, "c1", "pods", "default")
	if err != nil {
		t.Fatal(err)
	}
	if event := next(second); event.Type != "RESET" {
		t.Fatalf("a late subscriber starts from a snapshot: %+v", event)
	}
	for {
		event := next(first)
		if event.Type == "ADDED" {
			data, _ := json.Marshal(event)
			if strings.Contains(string(data), "s3cr3t") {
				t.Fatalf("watch leaked: %s", data)
			}
			break
		}
	}
	api.mu.Lock()
	lists := api.listCalls
	api.mu.Unlock()
	if lists > 3 {
		t.Fatalf("subscribers must share the watch; %d lists", lists)
	}
	cancelFirst()
	cancelSecond()
	if _, _, err := service.Subscribe(context.Background(), admin, "c1", "secrets", "default"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("secrets must not be watched: %v", err)
	}
}
