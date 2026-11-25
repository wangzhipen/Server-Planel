package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sync"
	"time"
)

// Event is what the hub pushes to a subscriber. "RESET" carries the full
// current list (after subscribing and after every relist); ADDED, MODIFIED
// and DELETED carry one object; "STATUS" reports a broken watch.
type Event struct {
	// Stream names the subscription ("resource:namespace") on a connection
	// that carries several.
	Stream  string           `json:"stream,omitempty"`
	Type    string           `json:"type"`
	Object  map[string]any   `json:"object,omitempty"`
	Items   []map[string]any `json:"items,omitempty"`
	Message string           `json:"message,omitempty"`
}

type watchKey struct{ cluster, resource, namespace string }

// Hub shares one watch per cluster, resource and namespace between every
// page and user looking at it. It reads as the server-panel account; the
// service checks each subscriber's own RBAC before subscribing it. Only
// watched lists are kept in memory, and a list nobody watches is released
// after a short grace period.
type Hub struct {
	service *Service
	grace   time.Duration
	mu      sync.Mutex
	watches map[watchKey]*watch
}

type watch struct {
	hub         *Hub
	key         watchKey
	resource    Resource
	cancel      context.CancelFunc
	mu          sync.Mutex
	items       map[string]map[string]any // uid -> redacted object
	synced      bool
	subscribers map[chan Event]struct{}
	idleTimer   *time.Timer
}

const subscriberBuffer = 256

// Watchable kinds: Secrets are never watched (the panel account cannot read
// them, and their lists are fetched per request as the user).
func Watchable(resource Resource) bool { return resource.Name != "secrets" }

func (s *Service) watchHub() *Hub {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hub == nil {
		s.hub = &Hub{service: s, grace: 30 * time.Second, watches: map[watchKey]*watch{}}
	}
	return s.hub
}

// subscribe returns a channel of events and a function to unsubscribe. The
// channel is closed when the subscriber falls too far behind; the browser
// then reconnects and starts again from a RESET.
func (h *Hub) subscribe(cluster Cluster, resource Resource, namespace string) (<-chan Event, func()) {
	key := watchKey{cluster.ID, resource.Name, namespace}
	h.mu.Lock()
	w := h.watches[key]
	if w == nil {
		ctx, cancel := context.WithCancel(context.Background())
		w = &watch{hub: h, key: key, resource: resource, cancel: cancel, items: map[string]map[string]any{}, subscribers: map[chan Event]struct{}{}}
		h.watches[key] = w
		go w.run(ctx, cluster)
	}
	channel := make(chan Event, subscriberBuffer)
	w.mu.Lock()
	if w.idleTimer != nil {
		w.idleTimer.Stop()
		w.idleTimer = nil
	}
	w.subscribers[channel] = struct{}{}
	if w.synced {
		channel <- Event{Type: "RESET", Items: w.snapshot()}
	}
	w.mu.Unlock()
	h.mu.Unlock()
	return channel, func() { w.unsubscribe(channel) }
}

func (w *watch) unsubscribe(channel chan Event) {
	w.mu.Lock()
	if _, ok := w.subscribers[channel]; ok {
		delete(w.subscribers, channel)
		close(channel)
	}
	if len(w.subscribers) == 0 && w.idleTimer == nil {
		w.idleTimer = time.AfterFunc(w.hub.grace, w.releaseIfIdle)
	}
	w.mu.Unlock()
}

func (w *watch) releaseIfIdle() {
	w.hub.mu.Lock()
	defer w.hub.mu.Unlock()
	w.mu.Lock()
	idle := len(w.subscribers) == 0
	w.mu.Unlock()
	if idle && w.hub.watches[w.key] == w {
		delete(w.hub.watches, w.key)
		w.cancel()
	}
}

func (h *Hub) dropCluster(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, w := range h.watches {
		if key.cluster == id {
			delete(h.watches, key)
			w.cancel()
			w.mu.Lock()
			for channel := range w.subscribers {
				close(channel)
			}
			w.subscribers = map[chan Event]struct{}{}
			w.mu.Unlock()
		}
	}
}

func (w *watch) snapshot() []map[string]any {
	out := make([]map[string]any, 0, len(w.items))
	for _, item := range w.items {
		out = append(out, item)
	}
	return out
}

// broadcast sends to every subscriber; one that cannot keep up is dropped.
func (w *watch) broadcast(event Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for channel := range w.subscribers {
		select {
		case channel <- event:
		default:
			delete(w.subscribers, channel)
			close(channel)
		}
	}
}

func (w *watch) run(ctx context.Context, cluster Cluster) {
	backoff := time.Second
	version := ""
	expiredAfterList := 0
	for ctx.Err() == nil {
		client, err := w.hub.service.client(ctx, cluster)
		listed := false
		if err == nil && version == "" {
			version, err = w.relist(ctx, client)
			listed = err == nil
		}
		if err == nil {
			version, err = w.follow(ctx, client, version)
		}
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errExpired) {
			version = "" // too old: list again
			if !listed {
				expiredAfterList = 0
				continue
			}
			// The version from a fresh list was already too old to watch.
			// Relist once straight away, then back off, so a server that
			// keeps expiring the watch is not hit with a tight list loop.
			expiredAfterList++
			if expiredAfterList == 1 {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		expiredAfterList = 0
		if err == nil {
			backoff = time.Second // the server ended the watch; resume
			continue
		}
		w.broadcast(Event{Type: "STATUS", Message: err.Error()})
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

var errExpired = errors.New("watch expired")

// relist reads the whole list (in pages) and publishes a RESET.
func (w *watch) relist(ctx context.Context, client *Client) (string, error) {
	items := map[string]map[string]any{}
	next, version := "", ""
	for {
		query := url.Values{"limit": {"500"}}
		if next != "" {
			query.Set("continue", next)
		}
		var list struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
				Continue        string `json:"continue"`
			} `json:"metadata"`
			Items []map[string]any `json:"items"`
		}
		if err := client.Do(ctx, Request{Path: w.resource.Path(w.key.namespace, ""), Query: query}, &list); err != nil {
			return "", err
		}
		for _, item := range list.Items {
			item["kind"], item["apiVersion"] = w.resource.Kind, w.resource.APIVersion()
			items[uid(item)] = Redact(item)
		}
		version, next = list.Metadata.ResourceVersion, list.Metadata.Continue
		if next == "" {
			break
		}
	}
	w.mu.Lock()
	w.items, w.synced = items, true
	w.mu.Unlock()
	w.broadcast(Event{Type: "RESET", Items: w.snapshotLocked()})
	return version, nil
}

func (w *watch) snapshotLocked() []map[string]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.snapshot()
}

// follow streams changes from version until the server ends the watch.
func (w *watch) follow(ctx context.Context, client *Client, version string) (string, error) {
	query := url.Values{"watch": {"1"}, "resourceVersion": {version}, "allowWatchBookmarks": {"true"}, "timeoutSeconds": {"300"}}
	body, err := client.Stream(ctx, Request{Path: w.resource.Path(w.key.namespace, ""), Query: query})
	if err != nil {
		if IsStatus(err, 410) {
			return "", errExpired
		}
		return version, err
	}
	defer body.Close()
	decoder := json.NewDecoder(body)
	for {
		var event struct {
			Type   string         `json:"type"`
			Object map[string]any `json:"object"`
		}
		if err := decoder.Decode(&event); err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return version, nil
			}
			return version, err
		}
		metadata, _ := event.Object["metadata"].(map[string]any)
		if rv, _ := metadata["resourceVersion"].(string); rv != "" {
			version = rv
		}
		switch event.Type {
		case "BOOKMARK":
			continue
		case "ERROR":
			if code, _ := event.Object["code"].(float64); code == 410 {
				return "", errExpired
			}
			message, _ := event.Object["message"].(string)
			return version, errors.New(message)
		case "ADDED", "MODIFIED", "DELETED":
			event.Object["kind"], event.Object["apiVersion"] = w.resource.Kind, w.resource.APIVersion()
			object := Redact(event.Object)
			w.mu.Lock()
			if event.Type == "DELETED" {
				delete(w.items, uid(object))
			} else {
				w.items[uid(object)] = object
			}
			w.mu.Unlock()
			w.broadcast(Event{Type: event.Type, Object: object})
		}
	}
}

func uid(object map[string]any) string {
	metadata, _ := object["metadata"].(map[string]any)
	if id, _ := metadata["uid"].(string); id != "" {
		return id
	}
	namespace, _ := metadata["namespace"].(string)
	name, _ := metadata["name"].(string)
	return namespace + "/" + name
}
