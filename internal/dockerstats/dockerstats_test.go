package dockerstats

import "testing"

func TestParse(t *testing.T) {
	stats, err := Parse(`{"BlockIO":"1.2MB / 0B","CPUPerc":"12.50%","Container":"abc","ID":"abc123","MemPerc":"3.10%","MemUsage":"61MiB / 1.9GiB","Name":"web","NetIO":"1kB / 2kB","PIDs":"7"}
{"BlockIO":"0B / 0B","CPUPerc":"0.00%","ID":"def","MemPerc":"0.00%","MemUsage":"0B / 0B","Name":"idle","NetIO":"0B / 0B","PIDs":"0"}
`)
	if err != nil || len(stats) != 2 || stats[0].CPUPercent != 12.5 || stats[0].MemPercent != 3.1 || stats[0].PIDs != 7 || stats[0].Name != "web" {
		t.Fatalf("%+v %v", stats, err)
	}
	if _, err := Parse("permission denied while trying to connect to the Docker daemon socket"); err == nil {
		t.Fatal("permission errors must surface")
	}
	if stats, err := Parse(""); err != nil || len(stats) != 0 {
		t.Fatal("no containers is not an error")
	}
}
