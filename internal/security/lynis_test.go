package security

import "testing"

func TestContainerPromiscuousIsNotReported(t *testing.T) {
	output := "__REPORT__\nwarning[]=NETW-3015|Found promiscuous interface|veth5ed1b0a|-|\n" +
		"warning[]=NETW-3015|Found promiscuous interface|eth0|-|\nhardening_index=60\n"
	report, ok := parseLynisReport(output)
	if !ok || len(report.Warnings) != 1 || report.Warnings[0].Details != "eth0" {
		t.Fatalf("warnings=%+v", report.Warnings)
	}
}
