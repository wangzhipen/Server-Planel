package cloudsync

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func testSealer() Sealer {
	return Sealer{
		Seal: func(s string) (string, error) { return "enc:" + s, nil },
		Open: func(s string) (string, error) { return strings.TrimPrefix(s, "enc:"), nil },
	}
}

func TestStoreSaveRequiresSealerAndMasksKeys(t *testing.T) {
	ctx := context.Background()
	noSeal := NewStore(nil, Sealer{})
	if _, err := noSeal.Save(ctx, AccountInput{Name: "Ali", Provider: ProviderAliyun, Region: "cn-hangzhou", AccessKeyID: "LTAI12345678", AccessSecret: "secret"}); err != ErrNoSealer {
		t.Fatalf("expected ErrNoSealer, got %v", err)
	}

	store := NewStore(nil, testSealer())
	acc, err := store.Save(ctx, AccountInput{Name: "Ali Prod", Provider: ProviderAliyun, Region: "cn-hangzhou", AccessKeyID: "LTAI5tABCDEF123", AccessSecret: "super-secret"})
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if !acc.HasSecret || strings.Contains(acc.AccessKeyHint, "ABCDEF") {
		t.Fatalf("expected masked key hint and HasSecret=true, got %+v", acc)
	}
}

func TestSyncAliyunAndBackfillHostProfile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("Action") != "DescribeInstances" || r.URL.Query().Get("Signature") == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Instances": map[string]any{
				"Instance": []map[string]any{
					{
						"InstanceId":      "i-bp123",
						"InstanceName":    "prod-web-01",
						"RegionId":        "cn-hangzhou",
						"Status":          "Running",
						"Cpu":             4,
						"Memory":          8192,
						"ExpiredTime":     "2026-12-31T16:00Z",
						"PublicIpAddress": map[string]any{"IpAddress": []string{"47.98.1.10"}},
					},
				},
			},
		})
	}))
	defer srv.Close()

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ctx := context.Background()
	profiles := hostprofile.NewStore(db)
	if _, err := profiles.Save(ctx, hostprofile.Profile{HostID: "h1", Owner: "ops-team", Note: "keep me"}); err != nil {
		t.Fatal(err)
	}

	store := NewStore(db, testSealer())
	acc, err := store.Save(ctx, AccountInput{Name: "Aliyun", Provider: ProviderAliyun, Region: "cn-hangzhou", AccessKeyID: "LTAI12345678", AccessSecret: "mysecret"})
	if err != nil {
		t.Fatal(err)
	}

	panelHosts := []hosts.Host{{ID: "h1", Name: "web01", Address: "47.98.1.10"}}
	res, err := store.SyncAccount(ctx, acc.ID, panelHosts, profiles, ClientOptions{
		EndpointOverride: srv.URL,
		Now:              func() time.Time { return time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("SyncAccount failed: %v", err)
	}
	if len(res.Instances) != 1 || res.MatchedHosts != 1 || res.BackfilledProfiles != 1 {
		t.Fatalf("unexpected sync result: %+v", res)
	}
	got, err := profiles.Get(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ExpiresOn != "2026-12-31" || got.Owner != "ops-team" || got.Note != "keep me" || got.Provider != "阿里云 ECS" {
		t.Fatalf("unexpected backfilled profile: %+v", got)
	}
}

func TestSyncTencentAndCloudflare(t *testing.T) {
	ctx := context.Background()
	tcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "TC3-HMAC-SHA256 ") {
			http.Error(w, "missing tc3 auth", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Response": map[string]any{
				"InstanceSet": []map[string]any{
					{
						"InstanceId":        "ins-abc",
						"InstanceName":      "gz-node",
						"CPU":               2,
						"Memory":            4,
						"InstanceState":     "RUNNING",
						"ExpiredTime":       "2027-01-15T00:00:00Z",
						"PublicIpAddresses": []string{"119.29.1.2"},
					},
				},
			},
		})
	}))
	defer tcSrv.Close()

	store := NewStore(nil, testSealer())
	tcAcc, _ := store.Save(ctx, AccountInput{Name: "Tencent", Provider: ProviderTencent, Region: "ap-guangzhou", AccessKeyID: "AKID123456", AccessSecret: "secret"})
	res, err := store.SyncAccount(ctx, tcAcc.ID, nil, nil, ClientOptions{EndpointOverride: tcSrv.URL})
	if err != nil || len(res.Instances) != 1 || res.Instances[0].ExpiresOn != "2027-01-15" {
		t.Fatalf("tencent sync failed: err=%v res=%+v", err, res)
	}

	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/client/v4/zones?") || r.URL.Path == "/client/v4/zones" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result":  []map[string]any{{"id": "z1", "name": "example.com"}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result":  []map[string]any{{"name": "app.example.com", "type": "A", "content": "47.98.1.10", "ttl": 300, "proxied": true}},
		})
	}))
	defer cfSrv.Close()

	cfAcc, _ := store.Save(ctx, AccountInput{Name: "CF DNS", Provider: ProviderCloudflare, AccessSecret: "cf-token"})
	cfRes, err := store.SyncAccount(ctx, cfAcc.ID, nil, nil, ClientOptions{EndpointOverride: cfSrv.URL})
	if err != nil || len(cfRes.DNSRecords) != 1 || cfRes.DNSRecords[0].Name != "app.example.com" {
		t.Fatalf("cloudflare sync failed: err=%v res=%+v", err, cfRes)
	}
}
