package backupcenter

import "testing"

func TestParseHostFacts(t *testing.T) {
	facts := ParseHostFacts("OS Ubuntu 24.04 LTS\r\nID ubuntu debian\nFREE 2048\nTOOL tar\nTOOL psql\n__OK__\n")
	if !facts.Online || facts.OS != "Ubuntu 24.04 LTS" || facts.Family != "debian" || facts.FreeBytes != 2048*1024 || len(facts.Tools) != 2 {
		t.Fatalf("%+v", facts)
	}
	if facts := ParseHostFacts("ID opencloudos rhel fedora\n"); facts.Online || facts.Family != "rhel" {
		t.Fatalf("cut off: %+v", facts)
	}
	if facts := ParseHostFacts("ID gentoo\nFREE x\n__OK__"); facts.Family != "" || facts.FreeBytes != 0 {
		t.Fatalf("unknown: %+v", facts)
	}
}
