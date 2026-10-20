package k8s

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// memoryStore is a generic object store behind the fake API server: reads,
// lists with label selectors, server-side apply (dry run too) and deletes.
type memoryStore struct {
	mu      sync.Mutex
	objects map[string]map[string]any // path -> object
	deletes []string
}

func newMemoryStore() *memoryStore { return &memoryStore{objects: map[string]map[string]any{}} }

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

func (m *memoryStore) serve(w http.ResponseWriter, r *http.Request) {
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
		var object map[string]any
		_ = json.NewDecoder(r.Body).Decode(&object)
		if str(object, "kind") == "Job" {
			object["status"] = map[string]any{"succeeded": 1}
		}
		if r.URL.Query().Get("dryRun") == "" {
			m.objects[path] = object
		}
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
