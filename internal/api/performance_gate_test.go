package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	hostrepository "github.com/dapenginfo/server-panel-v4/internal/repository/host"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	"github.com/dapenginfo/server-panel-v4/internal/testfixture/processmetrics"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func performanceGateEnabled() bool { return os.Getenv("PANEL_PERFORMANCE_GATE") == "1" }

var readGateResources = processmetrics.Read

// Real gateway -> service -> SQLite execution over loopback HTTP. Opt-in so
// ordinary unit tests stay cheap and measurements are not taken in parallel
// with unrelated tests. No remote host, production data or SSH probe is used.
func TestHostListPerformanceGate(t *testing.T) {
	if !performanceGateEnabled() {
		t.Skip("set PANEL_PERFORMANCE_GATE=1 for isolated measured gate")
	}
	gin.SetMode(gin.TestMode)
	for _, count := range []int{10, 100, 500} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hosts.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(4)
			_, err = db.Exec(`CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT, address TEXT, ssh_port INTEGER, rdp_port INTEGER, os TEXT, environment TEXT, monitor_type TEXT, connection_mode TEXT, credential_id TEXT, enabled INTEGER, created_at TEXT, updated_at TEXT)`)
			if err != nil {
				t.Fatal(err)
			}
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			for i := 0; i < count; i++ {
				if _, err = tx.Exec(`INSERT INTO hosts VALUES (?, ?, '192.0.2.1',22,3389,'linux','lab','auto','agent',NULL,1,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`, fmt.Sprint("perf-", i), fmt.Sprint("Host ", i)); err != nil {
					t.Fatal(err)
				}
			}
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
			engine := gin.New()
			var active, peak atomic.Int64
			engine.Use(func(c *gin.Context) {
				n := active.Add(1)
				defer active.Add(-1)
				for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
				}
				c.Set("server.panel.principal", v8server.Principal{ID: "perf", Role: "admin"})
				c.Next()
			})
			access := hosts.NewAccessResolver(hosts.NewSQLiteRepository(db), nil)
			RegisterHostRoutes(engine.Group("/api/v8"), NewHostHandler(hostservice.NewHostService(hostrepository.NewAccessAdapter(access))))
			server := httptest.NewServer(engine)
			defer server.Close()
			client := server.Client()
			client.Timeout = 5 * time.Second
			request := func() error {
				response, err := client.Get(server.URL + "/api/v8/hosts")
				if err != nil {
					return err
				}
				defer response.Body.Close()
				var body struct {
					Success bool              `json:"success"`
					Hosts   []json.RawMessage `json:"hosts"`
				}
				if err = json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&body); err != nil {
					return err
				}
				if response.StatusCode != 200 || !body.Success || len(body.Hosts) != count {
					return fmt.Errorf("status=%d records=%d", response.StatusCode, len(body.Hosts))
				}
				return nil
			}
			if err = request(); err != nil {
				t.Fatal(err)
			}
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			startResources, err := readGateResources()
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var latencies []float64
			var failures []error
			var wg sync.WaitGroup
			for worker := 0; worker < 4; worker++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; i < 5; i++ {
						start := time.Now()
						err := request()
						duration := float64(time.Since(start).Microseconds()) / 1000
						mu.Lock()
						latencies = append(latencies, duration)
						if err != nil {
							failures = append(failures, err)
						}
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			runtime.ReadMemStats(&after)
			endResources, err := readGateResources()
			if err != nil {
				t.Fatal(err)
			}
			if len(failures) > 0 {
				t.Fatal(failures)
			}
			sort.Float64s(latencies)
			p95 := latencies[(len(latencies)*95-1)/100]
			allocated := after.TotalAlloc - before.TotalAlloc
			metrics := map[string]any{"source": "real-http-sqlite", "hosts": count, "requests": len(latencies), "p95Ms": p95, "peakConcurrentHandlers": peak.Load(), "allocatedBytes": allocated, "rssBytes": endResources.RSS, "readBytes": endResources.ReadBytes - startResources.ReadBytes, "writeBytes": endResources.WriteBytes - startResources.WriteBytes}
			encoded, _ := json.Marshal(metrics)
			t.Log(string(encoded))
			if p95 > 2000 || allocated > 128<<20 || endResources.RSS > 512<<20 || endResources.ReadBytes-startResources.ReadBytes > 128<<20 || endResources.WriteBytes-startResources.WriteBytes > 8<<20 || peak.Load() > 4 || active.Load() != 0 {
				t.Fatalf("resource budget exceeded: %s", encoded)
			}
		})
	}
}
