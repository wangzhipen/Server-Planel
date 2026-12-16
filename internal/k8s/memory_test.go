package k8s

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
)

// memoryStore is a generic object store behind the fake API server: reads,
// lists with label selectors, server-side apply (dry run too) and deletes.
type memoryStore struct {
	mu       sync.Mutex
	objects  map[string]map[string]any // path -> object
	deletes  []string
	received map[string][]byte
	// logs answers pod log reads (pod path -> output); created pods are
	// recorded in created.
	logs    map[string]string
	created []map[string]any
	// applied, when set, sees every applied object before it is stored
	// (with the lock held), as a controller would act on it.
	applied func(m *memoryStore, path string, object map[string]any)
	// dryRuns are the paths applied as a dry run.
	dryRuns []string
}

func newMemoryStore() *memoryStore {
	return &memoryStore{objects: map[string]map[string]any{}, received: map[string][]byte{}, logs: map[string]string{}}
}

func (m *memoryStore) get(path string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.objects[path]
}

func matches(object map[string]any, selector string) bool {
	for _, part := range strings.Split(selector, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if str(object, "metadata", "labels", key) != value {
			return false
		}
	}
	return true
}

var headBytes = regexp.MustCompile(`head -c ([0-9]+)`)

// exec answers a non-terminal exec: stdout "DATA:<pod>", or with stdin the
// "head -c N" bytes are read and kept in received[pod].
func (m *memoryStore) exec(w http.ResponseWriter, r *http.Request) {
	pod := strings.Split(r.URL.Path, "/")[6]
	upgrader := websocket.Upgrader{Subprotocols: []string{"v4.channel.k8s.io"}}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	command := strings.Join(r.URL.Query()["command"], " ")
	if r.URL.Query().Get("stdin") == "true" {
		want, _ := strconv.Atoi(headBytes.FindStringSubmatch(command)[1])
		var got []byte
		for len(got) < want {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			got = append(got, data[1:]...)
		}
		m.mu.Lock()
		m.received[pod] = got
		m.mu.Unlock()
	} else {
		_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{1}, []byte("DATA:"+pod)...))
	}
	_ = conn.WriteMessage(websocket.BinaryMessage, append([]byte{3}, []byte(`{"status":"Success"}`)...))
	_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
}

func (m *memoryStore) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/exec") {
		m.exec(w, r)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	path := r.URL.Path
	switch r.Method {
	case http.MethodGet:
		if path == "/apis" {
			fmt.Fprint(w, `{"groups":[{"versions":[{"groupVersion":"apps/v1"}]},{"versions":[{"groupVersion":"batch/v1"}]}]}`)
			return
		}
		if object, ok := m.objects[path]; ok {
			_ = json.NewEncoder(w).Encode(object)
			return
		}
		if pod, ok := strings.CutSuffix(path, "/log"); ok {
			fmt.Fprint(w, m.logs[pod])
			return
		}
		parts := strings.Split(strings.Trim(path, "/"), "/")
		rest := parts[2:]
		if parts[0] == "apis" && len(parts) >= 3 {
			rest = parts[3:]
		}
		if !(len(rest) == 1 || (len(rest) == 3 && rest[0] == "namespaces")) {
			http.Error(w, `{"message":"not found","code":404}`, 404)
			return
		}
		// A collection: every stored object directly below the path, or
		// (cluster-wide) any namespace's objects of that resource.
		resource := path[strings.LastIndex(path, "/")+1:]
		var items []map[string]any
		keys := make([]string, 0, len(m.objects))
		for key := range m.objects {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			below := strings.HasPrefix(key, path+"/") && !strings.Contains(strings.TrimPrefix(key, path+"/"), "/")
			anywhere := !strings.Contains(path, "/namespaces/") && strings.Contains(key, "/"+resource+"/") && strings.HasPrefix(key, strings.TrimSuffix(path, resource))
			if (below || anywhere) && matches(m.objects[key], r.URL.Query().Get("labelSelector")) {
				items = append(items, m.objects[key])
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	case http.MethodPatch:
		if r.Header.Get("Content-Type") == "application/merge-patch+json" {
			current, ok := m.objects[path]
			if !ok {
				http.Error(w, `{"message":"not found","code":404}`, 404)
				return
			}
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			object := deepCopy(current).(map[string]any)
			mergePatch(object, patch)
			m.objects[path] = object
			_ = json.NewEncoder(w).Encode(object)
			return
		}
		if r.Header.Get("Content-Type") == "application/json-patch+json" {
			// Only "replace" at a top-level-relative path, as the panel sends.
			var ops []struct {
				Op, Path string
				Value    any
			}
			_ = json.NewDecoder(r.Body).Decode(&ops)
			object := deepCopy(m.objects[path]).(map[string]any)
			for _, op := range ops {
				keys := strings.Split(strings.TrimPrefix(op.Path, "/"), "/")
				parent := object
				for _, key := range keys[:len(keys)-1] {
					parent = parent[key].(map[string]any)
				}
				parent[keys[len(keys)-1]] = op.Value
			}
			if r.URL.Query().Get("dryRun") == "" {
				m.objects[path] = object
			}
			_ = json.NewEncoder(w).Encode(object)
			return
		}
		var object map[string]any
		_ = json.NewDecoder(r.Body).Decode(&object)
		if str(object, "kind") == "Pod" {
			object["status"] = map[string]any{"phase": "Running"}
		}
		if str(object, "kind") == "Job" {
			object["status"] = map[string]any{"succeeded": 1}
		}
		if str(object, "type") == "kubernetes.io/service-account-token" {
			// The token controller fills in the token (the fake accepts this one).
			object["data"] = map[string]any{"token": "c2EtdG9rZW4="}
		}
		if r.URL.Query().Get("dryRun") == "" {
			if m.applied != nil {
				m.applied(m, path, object)
			}
			m.objects[path] = object
		} else {
			m.dryRuns = append(m.dryRuns, path)
		}
		_ = json.NewEncoder(w).Encode(object)
	case http.MethodPost:
		var object map[string]any
		_ = json.NewDecoder(r.Body).Decode(&object)
		target := path + "/" + str(object, "metadata", "name")
		if _, exists := m.objects[target]; exists {
			http.Error(w, `{"message":"exists","code":409}`, 409)
			return
		}
		if str(object, "kind") == "Pod" {
			object["status"] = map[string]any{"phase": "Succeeded"}
		}
		m.objects[target] = object
		m.created = append(m.created, object)
		_ = json.NewEncoder(w).Encode(object)
	case http.MethodDelete:
		if _, ok := m.objects[path]; !ok {
			http.Error(w, `{"message":"not found","code":404}`, 404)
			return
		}
		delete(m.objects, path)
		m.deletes = append(m.deletes, path)
		fmt.Fprint(w, `{}`)
	default:
		http.Error(w, `{"message":"method"}`, 405)
	}
}
