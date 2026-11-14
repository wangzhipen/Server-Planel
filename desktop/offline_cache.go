//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Last known state (plan C7): the overview, hosts and alerts the panel last
// answered are kept on this computer, sealed to this Windows account, so a
// page opened while the panel cannot be reached (also after a restart of the
// client) shows them, marked with when they were read, instead of an error.
// Only reads of those pages are kept, only for the login that read them, and
// they are dropped when that login ends.

const (
	offlineEntryLimit = 1 << 20 // one answer
	offlineTotalLimit = 8 << 20 // everything for one panel
	offlineMaxAge     = 7 * 24 * time.Hour
	offlineSaveDelay  = 20 * time.Second
	headerCachedAt    = "X-Gateway-Cached-At"
)

// offlinePaths are the reads kept: exact paths, or prefixes ending in "/".
var offlinePaths = []string{
	"/api/v8/session",
	"/api/v8/account",
	"/api/v8/dashboard/",
	"/api/v8/monitoring/overview",
	"/api/v8/monitoring/status",
	"/api/v8/monitoring/current",
	"/api/v8/monitoring/hosts",
	"/api/v8/monitoring/alerts",
	"/api/v8/hosts",
	"/api/v8/hosts/",
	"/api/v8/alert-center/events",
	"/api/v8/alert-center/insights",
	"/api/v8/tasks",
	"/api/v8/audit",
	"/api/v8/probe/host-lines",
}

// offlineCacheable says whether a read is one of those kept. Anything that
// names a secret is never kept, whatever its path.
func offlineCacheable(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	lower := strings.ToLower(path)
	for _, word := range []string{"credential", "secret", "token", "password", "key", "enroll", "terminal", "download", "export"} {
		if strings.Contains(lower, word) {
			return false
		}
	}
	for _, kept := range offlinePaths {
		if strings.HasSuffix(kept, "/") && strings.HasPrefix(path, kept) || path == kept {
			return true
		}
	}
	return false
}

type offlineEntry struct {
	Body []byte    `json:"body"`
	At   time.Time `json:"at"`
}

type offlineStore struct {
	Login   string                  `json:"login"`
	Entries map[string]offlineEntry `json:"entries"`
}

// offlineCache is one panel's kept answers.
type offlineCache struct {
	file  string
	mu    sync.Mutex
	store offlineStore
	dirty bool
	timer *time.Timer
	// seal and open protect the file; DPAPI in the client, plain in tests.
	seal, open func([]byte) ([]byte, error)
}

func newOfflineCache(file string) *offlineCache {
	cache := &offlineCache{file: file, seal: protectData, open: unprotectData, store: offlineStore{Entries: map[string]offlineEntry{}}}
	cache.load()
	return cache
}

func (c *offlineCache) load() {
	sealed, err := os.ReadFile(c.file)
	if err != nil {
		return
	}
	raw, err := c.open(sealed)
	if err != nil {
		_ = os.Remove(c.file)
		return
	}
	var store offlineStore
	if json.Unmarshal(raw, &store) != nil || store.Entries == nil {
		return
	}
	cutoff := time.Now().Add(-offlineMaxAge)
	for key, entry := range store.Entries {
		if entry.At.Before(cutoff) {
			delete(store.Entries, key)
		}
	}
	c.store = store
}

// put keeps an answer read by the login given.
func (c *offlineCache) put(login, key string, body []byte, at time.Time) {
	if login == "" || len(body) > offlineEntryLimit {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.store.Login != login {
		c.store = offlineStore{Login: login, Entries: map[string]offlineEntry{}}
	}
	c.store.Entries[key] = offlineEntry{Body: body, At: at}
	c.trim()
	c.markDirty()
}

// get is the answer kept for the login given, if any.
func (c *offlineCache) get(login, key string) (offlineEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if login == "" || c.store.Login != login {
		return offlineEntry{}, false
	}
	entry, ok := c.store.Entries[key]
	if !ok || time.Since(entry.At) > offlineMaxAge {
		return offlineEntry{}, false
	}
	return entry, true
}

// forget drops everything, on this computer too.
func (c *offlineCache) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store = offlineStore{Entries: map[string]offlineEntry{}}
	c.dirty = false
	if c.timer != nil {
		c.timer.Stop()
	}
	_ = os.Remove(c.file)
}

// trim drops the oldest answers until the rest fit the limit.
func (c *offlineCache) trim() {
	total := 0
	keys := make([]string, 0, len(c.store.Entries))
	for key, entry := range c.store.Entries {
		total += len(entry.Body)
		keys = append(keys, key)
	}
	if total <= offlineTotalLimit {
		return
	}
	sort.Slice(keys, func(a, b int) bool { return c.store.Entries[keys[a]].At.Before(c.store.Entries[keys[b]].At) })
	for _, key := range keys {
		if total <= offlineTotalLimit {
			break
		}
		total -= len(c.store.Entries[key].Body)
		delete(c.store.Entries, key)
	}
}

func (c *offlineCache) markDirty() {
	c.dirty = true
	if c.timer == nil {
		c.timer = time.AfterFunc(offlineSaveDelay, func() { c.flush() })
	} else {
		c.timer.Reset(offlineSaveDelay)
	}
}

// flush writes the kept answers, sealed, if they changed.
func (c *offlineCache) flush() {
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return
	}
	raw, err := json.Marshal(c.store)
	c.dirty = false
	c.mu.Unlock()
	if err != nil {
		return
	}
	sealed, err := c.seal(raw)
	if err != nil {
		logf("offline copy: %v", err)
		return
	}
	if os.MkdirAll(filepath.Dir(c.file), 0o700) != nil {
		return
	}
	temporary := c.file + ".tmp"
	if os.WriteFile(temporary, sealed, 0o600) == nil {
		_ = os.Rename(temporary, c.file)
	}
}

// loginTag names the login the gateway holds now: a hash of its cookies, so
// answers read by one login are never shown to another.
func (g *Gateway) loginTag() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	names := make([]string, 0, len(g.cookies))
	for name, cookie := range g.cookies {
		if strings.Contains(strings.ToLower(name), "qr") || (!cookie.Expires.IsZero() && now.After(cookie.Expires)) {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	hash := sha256.New()
	for _, name := range names {
		hash.Write([]byte(name + "=" + g.cookies[name].Value + "\n"))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// keepForOffline copies a successful JSON read into the offline copy.
func (g *Gateway) keepForOffline(response *http.Response) {
	request := response.Request
	if g.offline == nil || request == nil || response.StatusCode != http.StatusOK || !offlineCacheable(request.Method, request.URL.Path) {
		return
	}
	if !strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "application/json") || response.Header.Get("Content-Encoding") != "" {
		return
	}
	if response.ContentLength > offlineEntryLimit {
		return
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, offlineEntryLimit+1))
	rest := response.Body
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), rest), rest}
	if err != nil || len(body) > offlineEntryLimit {
		return
	}
	g.offline.put(g.loginTag(), request.URL.RequestURI(), body, time.Now())
}

// serveOffline answers a read from the offline copy when the panel cannot be
// reached; false when there is none.
func (g *Gateway) serveOffline(writer http.ResponseWriter, request *http.Request, code string) bool {
	if g.offline == nil || code != "unreachable" || !offlineCacheable(request.Method, request.URL.Path) {
		return false
	}
	entry, ok := g.offline.get(g.loginTag(), request.URL.RequestURI())
	if !ok {
		return false
	}
	header := writer.Header()
	header.Set("Content-Type", "application/json")
	header.Set("Cache-Control", "no-store")
	header.Set("X-Gateway-Error", code)
	header.Set(headerCachedAt, entry.At.UTC().Format(time.RFC3339))
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(entry.Body)
	return true
}
