package agentclient

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestParseProcStatReadsModesAndCounters(t *testing.T) {
	node := &monitoring.NodeSample{}
	parseProcStat("cpu  100 20 300 4000 50 6 7 80 0 0\ncpu0 1 2 3 4 5 6 7 8 0 0\nintr 900 1 2\nctxt 77\nprocesses 55\nprocs_running 3\nprocs_blocked 1\n", node)
	if node.CPUSeconds["user"] != 1 || node.CPUSeconds["nice"] != 0.2 || node.CPUSeconds["idle"] != 40 || node.CPUSeconds["steal"] != 0.8 {
		t.Fatalf("modes: %v", node.CPUSeconds)
	}
	if node.Interrupts != 900 || node.ContextSwitches != 77 || node.Forks != 55 || node.ProcsRunning != 3 || node.ProcsBlocked != 1 {
		t.Fatalf("counters: %+v", node)
	}
}

func TestParseNetworkProtocolCounters(t *testing.T) {
	node := &monitoring.NodeSample{}
	parseSNMP("Ip: Forwarding\nIp: 1\nTcp: RtoAlgorithm CurrEstab OutSegs RetransSegs\nTcp: 1 12 3000 45\nUdp: InDatagrams\nUdp: 5\n", node)
	parseSockstat("sockets: used 100\nTCP: inuse 5 orphan 0 tw 2 alloc 7 mem 1\nUDP: inuse 1\n", node)
	if node.TCPEstablished != 12 || node.TCPOutSegments != 3000 || node.TCPRetransmits != 45 || node.TCPInUse != 5 || node.TCPTimeWait != 2 {
		t.Fatalf("%+v", node)
	}
}

func TestParseDiskstatsKeepsOnlyWholeDisks(t *testing.T) {
	raw := " 253 0 vda 10 0 2048 500 20 0 4096 1500 0 2500 2000\n 253 1 vda1 9 0 2000 400 19 0 4000 1400 0 2400 1900\n"
	disks := parseDiskstats(raw, func(name string) bool { return name == "vda" })
	if len(disks) != 1 {
		t.Fatalf("%+v", disks)
	}
	disk := disks[0]
	if disk.Reads != 10 || disk.ReadBytes != 2048*512 || disk.Writes != 20 || disk.WrittenBytes != 4096*512 || disk.IOSeconds != 2.5 || disk.ReadTimeSeconds != 0.5 || disk.WriteTimeSeconds != 1.5 {
		t.Fatalf("%+v", disk)
	}
}

func TestParseNetDevSkipsVirtualInterfaces(t *testing.T) {
	raw := "Inter-|   Receive\n face |bytes packets errs drop fifo frame compressed multicast|bytes packets errs drop fifo colls carrier compressed\n    lo: 1 1 0 0 0 0 0 0 1 1 0 0 0 0 0 0\n  eth0: 100 2 3 4 0 0 0 0 200 5 6 7 0 0 0 0\nveth1a: 9 9 0 0 0 0 0 0 9 9 0 0 0 0 0 0\n"
	network := parseNetDev(raw)
	if len(network) != 1 || network[0] != (monitoring.NodeNetwork{Interface: "eth0", RXBytes: 100, RXPackets: 2, RXErrors: 3, RXDrops: 4, TXBytes: 200, TXPackets: 5, TXErrors: 6, TXDrops: 7}) {
		t.Fatalf("%+v", network)
	}
}
