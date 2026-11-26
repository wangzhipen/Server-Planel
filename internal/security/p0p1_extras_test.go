package security

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestFleetBanValidationAndDBPersistence(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	SetFleetBanDB(db)
	defer SetFleetBanDB(nil)

	if _, err := ValidateBanIP("127.0.0.1"); err == nil {
		t.Fatal("expected loopback IP to be rejected")
	}
	if _, err := ValidateBanIP("1.2.3.4; rm -rf /"); err == nil {
		t.Fatal("expected injection to be rejected")
	}
	if _, err := ValidateBanIP("10.0.0.0/4"); err == nil {
		t.Fatal("expected overly broad CIDR to be rejected")
	}

	ip, err := ValidateBanIP("203.0.113.45")
	if err != nil || ip != "203.0.113.45" {
		t.Fatalf("unexpected valid IP error: %v", err)
	}
	cmd, err := BuildLinuxBanCommand(ip, false)
	if err != nil || !strings.Contains(cmd, "203.0.113.45") {
		t.Fatalf("unexpected ban cmd: %q err=%v", cmd, err)
	}

	rec, err := SaveFleetBan(context.Background(), FleetBanRecord{
		IP: ip, Reason: "SSH brute force", TTLHours: 24, AppliedHosts: 3, CreatedBy: "admin",
	})
	if err != nil {
		t.Fatal(err)
	}
	list := ListFleetBans(context.Background())
	if len(list) != 1 || list[0].IP != ip {
		t.Fatalf("expected 1 persisted fleet ban, got %+v", list)
	}
	liftedIP, err := MarkFleetBanLifted(context.Background(), rec.ID)
	if err != nil || liftedIP != ip {
		t.Fatalf("expected lifted IP %s, got %s err=%v", ip, liftedIP, err)
	}
}

func TestSecretHygieneParser(t *testing.T) {
	raw := "private_key\t644\t/root/.ssh/id_rsa\nenv_file\t644\t/var/www/app/.env\n"
	rep := ParseSecretHygieneOutput("host-1", raw)
	if len(rep.Findings) != 2 || rep.Findings[0].Severity != "high" || rep.Findings[1].Kind != "env_file" {
		t.Fatalf("unexpected hygiene report: %+v", rep)
	}
}

func TestSensitivePathProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.git/HEAD" {
			_, _ = w.Write([]byte("ref: refs/heads/main\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	if blocked := probeSensitivePaths(context.Background(), srv.URL, false); len(blocked) != 0 {
		t.Fatalf("expected loopback SSRF to be blocked when allowPrivate=false, got %+v", blocked)
	}
	findings := probeSensitivePaths(context.Background(), srv.URL, true)
	if len(findings) != 1 || findings[0].Path != "/.git/HEAD" || !findings[0].Exposed {
		t.Fatalf("expected /.git/HEAD leak finding, got %+v", findings)
	}
}
