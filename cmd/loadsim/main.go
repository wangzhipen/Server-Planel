// Command loadsim runs a concurrent API load and soak simulation against a
// Server Panel V8 instance, reporting p50/p95/p99 latency, throughput, gzip
// compression ratio, and error rate.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type summary struct {
	Requests   int64   `json:"requests"`
	Errors     int64   `json:"errors"`
	ErrorRate  float64 `json:"errorRate"`
	RPS        float64 `json:"rps"`
	P50Ms      float64 `json:"p50Ms"`
	P95Ms      float64 `json:"p95Ms"`
	P99Ms      float64 `json:"p99Ms"`
	WireBytes  int64   `json:"wireBytes"`
	RawBytes   int64   `json:"rawBytes"`
	GzipSaved  float64 `json:"gzipSavedPct"`
	DurationMs int64   `json:"durationMs"`
}

func percentile(sorted []time.Duration, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return float64(sorted[idx].Microseconds()) / 1000.0
}

func computeSummary(latencies []time.Duration, errors, wireBytes, rawBytes int64, elapsed time.Duration) summary {
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	total := int64(len(latencies))
	secs := elapsed.Seconds()
	if secs <= 0 {
		secs = 0.001
	}
	var errRate float64
	if total > 0 {
		errRate = float64(errors) / float64(total)
	}
	var saved float64
	if rawBytes > 0 && wireBytes <= rawBytes {
		saved = (1.0 - float64(wireBytes)/float64(rawBytes)) * 100.0
	}
	return summary{
		Requests:   total,
		Errors:     errors,
		ErrorRate:  errRate,
		RPS:        float64(total) / secs,
		P50Ms:      percentile(latencies, 0.50),
		P95Ms:      percentile(latencies, 0.95),
		P99Ms:      percentile(latencies, 0.99),
		WireBytes:  wireBytes,
		RawBytes:   rawBytes,
		GzipSaved:  saved,
		DurationMs: elapsed.Milliseconds(),
	}
}

func main() {
	baseURL := flag.String("base", "http://127.0.0.1:3000", "Panel base URL")
	username := flag.String("username", "admin", "Panel username")
	password := flag.String("password", "", "Panel password (or PANEL_PASSWORD env)")
	concurrency := flag.Int("concurrency", 10, "Concurrent virtual operators")
	duration := flag.Duration("duration", 15*time.Second, "Load test duration")
	insecure := flag.Bool("insecure", true, "Skip TLS verification for self-signed test panels")
	maxP95Ms := flag.Float64("max-p95-ms", 1500, "Fail if p95 latency exceeds this threshold (ms)")
	flag.Parse()

	pass := *password
	if pass == "" {
		pass = os.Getenv("PANEL_PASSWORD")
	}
	if pass == "" {
		fmt.Fprintln(os.Stderr, "error: -password or PANEL_PASSWORD is required")
		os.Exit(2)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:     jar,
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        *concurrency * 2,
			MaxIdleConnsPerHost: *concurrency * 2,
			DisableCompression:  true,                                       // measure wire vs decoded gzip explicitly
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: *insecure}, //nolint:gosec
		},
	}

	base := strings.TrimRight(*baseURL, "/")
	loginBody, _ := json.Marshal(map[string]string{"username": *username, "password": pass})
	resp, err := client.Post(base+"/api/v8/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		fmt.Fprintf(os.Stderr, "login failed: %v\n", err)
		os.Exit(1)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "login HTTP %d\n", resp.StatusCode)
		os.Exit(1)
	}

	endpoints := []string{
		"/api/v8/hosts",
		"/api/v8/dashboard/operations",
		"/api/v8/monitoring/overview",
		"/api/v8/system/self-check",
	}

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()

	var (
		mu        sync.Mutex
		latencies = make([]time.Duration, 0, 1024)
		errCount  int64
		wireBytes int64
		rawBytes  int64
		wg        sync.WaitGroup
	)

	started := time.Now()
	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			idx := workerID
			for ctx.Err() == nil {
				path := endpoints[idx%len(endpoints)]
				idx++
				t0 := time.Now()
				req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
				if reqErr != nil {
					break
				}
				req.Header.Set("Accept-Encoding", "gzip")
				r, doErr := client.Do(req)
				elapsed := time.Since(t0)
				if doErr != nil {
					if ctx.Err() != nil {
						break
					}
					atomic.AddInt64(&errCount, 1)
					mu.Lock()
					latencies = append(latencies, elapsed)
					mu.Unlock()
					continue
				}
				wire, _ := io.ReadAll(r.Body)
				r.Body.Close()
				atomic.AddInt64(&wireBytes, int64(len(wire)))
				if r.Header.Get("Content-Encoding") == "gzip" {
					if gr, gerr := gzip.NewReader(bytes.NewReader(wire)); gerr == nil {
						raw, _ := io.ReadAll(gr)
						_ = gr.Close()
						atomic.AddInt64(&rawBytes, int64(len(raw)))
					} else {
						atomic.AddInt64(&rawBytes, int64(len(wire)))
					}
				} else {
					atomic.AddInt64(&rawBytes, int64(len(wire)))
				}
				if r.StatusCode >= 400 {
					atomic.AddInt64(&errCount, 1)
				}
				mu.Lock()
				latencies = append(latencies, elapsed)
				mu.Unlock()
			}
		}(w)
	}
	wg.Wait()

	out := computeSummary(latencies, errCount, wireBytes, rawBytes, time.Since(started))
	enc, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(enc))

	if out.ErrorRate > 0.01 || (*maxP95Ms > 0 && out.P95Ms > *maxP95Ms) {
		fmt.Fprintf(os.Stderr, "threshold failed: errorRate=%.4f p95Ms=%.2f (max %.2f)\n", out.ErrorRate, out.P95Ms, *maxP95Ms)
		os.Exit(1)
	}
}
