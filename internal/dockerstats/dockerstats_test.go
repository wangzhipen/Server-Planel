package dockerstats

import "testing"

func TestParse(t *testing.T) {
	stats, err := Parse("N\tabc123def4567890\tweb\nN\tfff000\tidle\nS\tabc123def456\t12.50%\t61MiB / 1.9GiB\t3.10%\t1kB / 2kB\t1.2MB / 0B\t7\nS\tidle\t0.00%\t0B / 0B\t0.00%\t0B / 0B\t0B / 0B\t0\n")
	if err != nil || len(stats) != 2 || stats[0].CPUPercent != 12.5 || stats[0].MemPercent != 3.1 || stats[0].PIDs != 7 || stats[0].Name != "web" || stats[0].ID != "abc123def4567890" || stats[1].Name != "idle" {
		t.Fatalf("%+v %v", stats, err)
	}
	if _, err := Parse("permission denied while trying to connect to the Docker daemon socket"); err == nil {
		t.Fatal("permission errors must surface")
	}
	if stats, err := Parse(""); err != nil || len(stats) != 0 {
		t.Fatal("no containers is not an error")
	}
}
