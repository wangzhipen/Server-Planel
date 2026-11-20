package portmap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A deleted mapping comes back from the recycle bin as it was (B8-06).
func TestKeptMappingIsPutBackAndWithdrawn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portmap.json")
	s := &Service{Path: path}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	rule := Rule{ID: "m1", HostID: "h1", Name: "db", TargetHost: "127.0.0.1", TargetPort: 5432, ListenPort: 39001, CreatedAt: time.Now()}
	if err := s.PutBack(rule); err != nil {
		t.Fatal(err)
	}
	kept, ok := s.Kept("m1")
	if !ok || kept.ListenPort != 39001 {
		t.Fatalf("kept=%+v ok=%v", kept, ok)
	}
	if err := s.PutBack(rule); err == nil {
		t.Fatal("a mapping with the same ID must be refused")
	}
	other := rule
	other.ID = "m2"
	if err := s.PutBack(other); err != ErrPortInUse {
		t.Fatalf("same port err=%v, want ErrPortInUse", err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"m1"`) {
		t.Fatal("the restored mapping was not saved")
	}
	if err := s.Withdraw("m1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Kept("m1"); ok {
		t.Fatal("withdraw left the mapping")
	}
}
