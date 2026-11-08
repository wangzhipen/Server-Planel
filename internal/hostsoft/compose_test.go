package hostsoft

import (
	"strings"
	"testing"
)

func TestComposeFilePath(t *testing.T) {
	for _, good := range []string{"/opt/app/compose.yml", "/srv/my-site/docker-compose.yaml"} {
		if _, err := checkComposeFile(good); err != nil {
			t.Fatalf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"compose.yml", "/opt/app/other.yml", "/opt/../etc/compose.yml", "/opt/a b/compose.yml"} {
		if _, err := checkComposeFile(bad); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}

func TestParseEnvMasksSecrets(t *testing.T) {
	entries := parseEnv("# db\nDB_HOST=db\nDB_PASSWORD='s3cret'\nexport TZ=\"Asia/Shanghai\"\nEMPTY_TOKEN=\n")
	if len(entries) != 4 || entries[0].Value != "db" || !entries[1].Secret || entries[1].Value != maskedValue || entries[2].Value != "Asia/Shanghai" || entries[3].Secret {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestMergeEnv(t *testing.T) {
	old := "# database\nDB_HOST=db\nDB_PASSWORD='s3cret'\nOLD=1\n"
	content, err := mergeEnv(old, []EnvEntry{{Key: "DB_HOST", Value: "db2"}, {Key: "DB_PASSWORD", Value: maskedValue, Keep: true}, {Key: "GREETING", Value: "hello world"}})
	if err != nil {
		t.Fatal(err)
	}
	if content != "# database\nDB_HOST=db2\nDB_PASSWORD='s3cret'\nGREETING='hello world'\n" {
		t.Fatalf("content = %q", content)
	}
	if _, err := mergeEnv(old, []EnvEntry{{Key: "MISSING", Keep: true}}); err == nil {
		t.Fatal("kept a key that is not there")
	}
	if _, err := mergeEnv("", []EnvEntry{{Key: "A", Value: "x\ny"}}); err == nil {
		t.Fatal("newline accepted")
	}
	if fresh, _ := mergeEnv("", []EnvEntry{{Key: "A", Value: "it's \"x\""}, {Key: "B", Value: "$HOME/x y"}}); !strings.Contains(fresh, `A="it's \"x\""`) || !strings.Contains(fresh, "B='$HOME/x y'") {
		t.Fatalf("fresh = %q", fresh)
	}
	if _, err := mergeEnv("", []EnvEntry{{Key: "A", Value: "it's $x"}}); err == nil {
		t.Fatal("quote and dollar accepted")
	}
}

func TestParseComposePs(t *testing.T) {
	lines := `{"Name":"app-web-1","Service":"web","Image":"nginx","State":"running","Health":"healthy","Status":"Up 2 hours (healthy)","Publishers":[{"URL":"0.0.0.0","TargetPort":80,"PublishedPort":8080,"Protocol":"tcp"}]}
{"Name":"app-db-1","Service":"db","Image":"mysql:8","State":"exited","Status":"Exited (1) 3 minutes ago"}`
	services := parseComposePs(lines)
	if len(services) != 2 || services[0].Ports != "0.0.0.0:8080->80/tcp" || services[0].Health != "healthy" || services[1].State != "exited" {
		t.Fatalf("services = %+v", services)
	}
	if got := parseComposePs(`[{"Name":"x-1","Service":"x","State":"running","Ports":"80/tcp"}]`); len(got) != 1 || got[0].Ports != "80/tcp" {
		t.Fatalf("array = %+v", got)
	}
}
