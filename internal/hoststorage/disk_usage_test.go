package hoststorage

import "testing"

func TestDiskUsageCommandAndParser(t *testing.T) {
	if _, err := BuildDiskUsageCommand("/var/log; rm -rf /"); err == nil {
		t.Fatal("expected shell injection to be rejected")
	}
	cmd, err := BuildDiskUsageCommand("/var")
	if err != nil || cmd == "" {
		t.Fatalf("unexpected error: %v", err)
	}

	raw := "1000\t/var\n600\t/var/lib\n300\t/var/log\n100\t/var/cache\n"
	rep := ParseDiskUsageOutput("/var", raw, 10)
	if rep.TotalBytes != 1000*1024 {
		t.Fatalf("expected 1000KiB total, got %d", rep.TotalBytes)
	}
	if len(rep.Entries) != 3 || rep.Entries[0].Path != "/var/lib" || rep.Entries[0].Percent != 60 {
		t.Fatalf("unexpected entries: %+v", rep.Entries)
	}
}
