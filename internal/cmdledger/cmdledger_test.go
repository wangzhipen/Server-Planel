package cmdledger

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func payload(value any) []byte { raw, _ := json.Marshal(value); return raw }

func TestClassifyListsChangesAndSkipsReads(t *testing.T) {
	cases := []struct {
		purpose string
		body    any
		change  bool
		summary string
	}{
		{PurposeOperations, protocol.OperationRequest{Area: "services", Action: "restart", Name: "nginx"}, true, "services restart nginx"},
		{PurposeOperations, protocol.OperationRequest{Area: "services", Action: "list"}, false, ""},
		{PurposeOperations, protocol.OperationRequest{Area: "exec", Action: "root", Command: "useradd backup"}, true, "exec root: useradd backup"},
		{PurposeFile, protocol.FileRequest{Action: "write", Path: "/etc/nginx/nginx.conf"}, true, "file write /etc/nginx/nginx.conf"},
		{PurposeFile, protocol.FileRequest{Action: "rename", Path: "/srv/a", Target: "/srv/b"}, true, "file rename /srv/a → /srv/b"},
		{PurposeFile, protocol.FileRequest{Action: "list", Path: "/"}, false, ""},
		{PurposeFile, protocol.FileRequest{Action: "upload.chunk"}, false, ""},
		{PurposeTransfer, protocol.FileRequest{Action: "upload.finalize", Path: "/srv/x"}, true, "file upload.finalize /srv/x"},
		{PurposeDocker, protocol.DockerRequest{Action: "remove", ContainerName: "shop-db"}, true, "docker remove shop-db"},
		{PurposeDocker, protocol.DockerRequest{Action: "logs", ContainerID: "abc"}, false, ""},
		{PurposeSoftware, protocol.SoftwareRequest{Operation: "install", Software: "nginx", Version: "1.26"}, true, "software install nginx 1.26"},
		{PurposeSoftware, protocol.SoftwareRequest{Operation: "inventory"}, false, ""},
		{PurposeDatabase, protocol.DatabaseRequest{Action: "delete_database", Engine: "mysql", Database: "shop"}, true, "database delete_database mysql shop"},
		{PurposeDatabase, protocol.DatabaseRequest{Action: "list_users", Engine: "mysql"}, false, ""},
		{"inventory", map[string]string{"action": "collect"}, false, ""},
		{"terminal", map[string]string{"action": "input"}, false, ""},
	}
	for _, item := range cases {
		got, change := Classify(item.purpose, payload(item.body))
		if change != item.change || got.Summary != item.summary {
			t.Errorf("%s %+v: change=%v summary=%q", item.purpose, item.body, change, got.Summary)
		}
	}
}

func TestClassifyRedactsSecretsAndClips(t *testing.T) {
	got, change := Classify(PurposeOperations, payload(protocol.OperationRequest{Area: "exec", Action: "shell", Command: "mysql --password=hunter2 -e 'select 1'" + strings.Repeat(" x", 400)}))
	if !change || strings.Contains(got.Summary, "hunter2") {
		t.Fatalf("secret kept: %q", got.Summary)
	}
	if len([]rune(got.Summary)) > MaxSummary+1 {
		t.Fatalf("summary not clipped: %d", len([]rune(got.Summary)))
	}
}

func TestBookChainsAcrossReopenAndRollover(t *testing.T) {
	dir := t.TempDir()
	key := Key("credential")
	emitted := []Entry{}
	book, err := OpenBook(dir, key, func(entry Entry) { emitted = append(emitted, entry) })
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"c1", "c2"} {
		if _, err = book.Append(Entry{CommandID: id, Purpose: PurposeOperations, Summary: "services restart nginx", Phase: PhaseReceived}); err != nil {
			t.Fatal(err)
		}
	}
	// A restarted Agent continues the chain; a rolled file still counts.
	if err = os.Rename(book.Path, book.Path+".1"); err != nil {
		t.Fatal(err)
	}
	again, err := OpenBook(dir, key, func(entry Entry) { emitted = append(emitted, entry) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = again.Append(Entry{CommandID: "c2", Purpose: PurposeOperations, Phase: PhaseFinished, Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if len(emitted) != 3 || emitted[2].Seq != 3 || emitted[2].Prev != emitted[1].Hash {
		t.Fatalf("chain broken across reopen: %+v", emitted)
	}
	if bad := Verify(key, "", 0, emitted); bad != -1 {
		t.Fatalf("intact chain failed at %d", bad)
	}
	// Roundtrip through event fields, as the panel receives it.
	back := FromFields(emitted[1].Fields(), emitted[1].Summary)
	if back != emitted[1] {
		t.Fatalf("fields roundtrip: %+v != %+v", back, emitted[1])
	}
	tampered := append([]Entry(nil), emitted...)
	tampered[1].Summary = "something else"
	if bad := Verify(key, "", 0, tampered); bad != 1 {
		t.Fatalf("edit not found: %d", bad)
	}
	if bad := Verify(key, "", 0, []Entry{emitted[0], emitted[2]}); bad != 1 {
		t.Fatalf("deletion not found: %d", bad)
	}
	if bad := Verify(Key("other"), "", 0, emitted); bad != 0 {
		t.Fatalf("wrong key accepted: %d", bad)
	}
}
