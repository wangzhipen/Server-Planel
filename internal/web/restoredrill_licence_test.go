package web

import (
	"context"
	"database/sql"
	"testing"
)

// Drill machines take no licence seat, and the machine a drill is making
// may register over the limit exactly once.
func TestDrillMachinesTakeNoLicenceSeat(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE agents (agent_id TEXT, host_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO agents VALUES ('a1','h1'),('a2','h2'),('a3','drill-host')"); err != nil {
		t.Fatal(err)
	}
	server := &Server{services: Services{Database: db}}
	drillHosts.add("drill-host")
	t.Cleanup(func() { drillHosts.remove("drill-host") })
	if count, err := server.licensedAgents(context.Background()); err != nil || count != 2 {
		t.Fatalf("licensed agents = %d, %v; want 2 (the drill machine left out)", count, err)
	}

	if drillHosts.takeSeat() {
		t.Fatal("a seat was free with no drill making a machine")
	}
	release := drillHosts.expect("drill-1")
	if !drillHosts.takeSeat() {
		t.Fatal("the drill's machine got no seat")
	}
	if drillHosts.takeSeat() {
		t.Fatal("one drill held two seats")
	}
	release()
	release2 := drillHosts.expect("drill-2")
	release2()
	if drillHosts.takeSeat() {
		t.Fatal("a seat stayed open after the drill's machine was made")
	}
}
