package market

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Discoverer resolves current versions from each app's mirror listing. The
// catalog is always served immediately: until a refresh completes (or when a
// mirror is unreachable) lines carry their known-good fallback versions.
type Discoverer struct {
	Client      *http.Client
	TTL         time.Duration
	Concurrency int

	mu         sync.Mutex
	entries    []Entry
	updated    time.Time
	refreshing bool
	failures   map[string]string
}

func NewDiscoverer() *Discoverer {
	return &Discoverer{
		Client:      &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConnsPerHost: 4}},
		TTL:         6 * time.Hour,
		Concurrency: 8,
		entries:     Apps(),
		failures:    map[string]string{},
	}
}

type CatalogState struct {
	Entries    []Entry           `json:"apps"`
	Updated    time.Time         `json:"updatedAt"`
	Refreshing bool              `json:"refreshing"`
	Failures   map[string]string `json:"discoveryFailures,omitempty"`
}

// Catalog returns the current catalog and starts a background refresh when
// it is stale (or when force is set).
func (d *Discoverer) Catalog(force bool) CatalogState {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.refreshing && (force || d.updated.IsZero() || time.Since(d.updated) > d.TTL) {
		d.refreshing = true
		go d.refresh()
	}
	out := make([]Entry, len(d.entries))
	for i, e := range d.entries {
		out[i] = e.clone()
	}
	failures := map[string]string{}
	for k, v := range d.failures {
		failures[k] = v
	}
	return CatalogState{Entries: out, Updated: d.updated, Refreshing: d.refreshing, Failures: failures}
}

// Entry returns one app with discovered versions.
func (d *Discoverer) Entry(id string) (Entry, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range d.entries {
		if e.ID == id {
			return e.clone(), true
		}
	}
	return Entry{}, false
}

func (d *Discoverer) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	base := Apps()
	results := make([]Entry, len(base))
	failures := map[string]string{}
	var fmu sync.Mutex
	sem := make(chan struct{}, max(1, d.Concurrency))
	var wg sync.WaitGroup
	for i, e := range base {
		results[i] = e
		if e.discover.URL == "" && e.discover.Dir == "" {
			continue
		}
		wg.Add(1)
		go func(i int, e Entry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			updated, err := d.discoverOne(ctx, e)
			if err != nil {
				fmu.Lock()
				failures[e.ID] = err.Error()
				fmu.Unlock()
				return
			}
			results[i] = updated
		}(i, e)
	}
	wg.Wait()
	d.mu.Lock()
	d.entries, d.failures, d.updated, d.refreshing = results, failures, time.Now(), false
	d.mu.Unlock()
}

func (d *Discoverer) get(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "server-panel-market/1")
	resp, err := d.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &httpError{url: url, code: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return string(body), err
}

type httpError struct {
	url  string
	code int
}

func (e *httpError) Error() string { return e.url + ": HTTP " + itoa(e.code) }

func (d *Discoverer) discoverOne(ctx context.Context, e Entry) (Entry, error) {
	spec := e.discover
	pattern, err := regexp.Compile(spec.Pattern)
	if err != nil {
		return e, err
	}
	found := map[string][]string{} // line -> versions
	collect := func(body, fixedLine string) {
		seen := map[string]bool{}
		for _, m := range pattern.FindAllStringSubmatch(body, -1) {
			v := m[1]
			if seen[v] || !e.versionRE.MatchString(v) {
				continue
			}
			seen[v] = true
			line := fixedLine
			if line == "" {
				l, ok := e.LineFor(v)
				if !ok {
					continue
				}
				line = l.ID
			}
			found[line] = append(found[line], v)
		}
	}
	switch {
	case spec.Dir != "":
		listing, err := d.get(ctx, spec.Dir)
		if err != nil {
			return e, err
		}
		dirs := regexp.MustCompile(spec.DirPattern).FindAllStringSubmatch(listing, -1)
		if len(dirs) == 0 {
			return e, &httpError{url: spec.Dir, code: 0}
		}
		newest := ""
		for _, m := range dirs {
			if m[1] > newest {
				newest = m[1]
			}
		}
		body, err := d.get(ctx, spec.Dir+newest+"/")
		if err != nil {
			return e, err
		}
		collect(body, "")
	case spec.PerLine:
		var firstErr error
		for _, line := range e.Lines {
			body, err := d.get(ctx, strings.ReplaceAll(spec.URL, "$LINE", line.ID))
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			collect(body, line.ID)
		}
		if len(found) == 0 && firstErr != nil {
			return e, firstErr
		}
	default:
		body, err := d.get(ctx, spec.URL)
		if err != nil {
			return e, err
		}
		collect(body, "")
	}
	keep := spec.Keep
	if keep <= 0 {
		keep = 3
	}
	static := map[string]bool{}
	lines := make([]Line, 0, len(e.Lines)+len(found))
	for _, l := range e.Lines {
		static[l.ID] = true
		if vs := found[l.ID]; len(vs) > 0 {
			sortVersionsDesc(vs)
			if len(vs) > keep {
				vs = vs[:keep]
			}
			l.Versions = vs
		}
		lines = append(lines, l)
	}
	if spec.AutoLine > 0 {
		var auto []Line
		for id, vs := range found {
			if static[id] || (spec.MinLine != "" && compareVersion(id, spec.MinLine) < 0) {
				continue
			}
			sortVersionsDesc(vs)
			if len(vs) > keep {
				vs = vs[:keep]
			}
			auto = append(auto, Line{ID: id, Versions: vs, Req: e.lastLineReq()})
		}
		sort.Slice(auto, func(i, j int) bool { return compareVersion(auto[i].ID, auto[j].ID) > 0 })
		if spec.MaxLines > 0 && len(auto) > spec.MaxLines {
			auto = auto[:spec.MaxLines]
		}
		lines = append(lines, auto...)
	}
	sort.SliceStable(lines, func(i, j int) bool { return compareVersion(lines[i].ID, lines[j].ID) < 0 })
	e.Lines = lines
	return e, nil
}
