package market

import (
	"strings"
	"testing"
)

func TestCompatibleEL(t *testing.T) {
	cases := []struct {
		id, version string
		want        int
	}{
		{"alinux", "3", 8}, {"alinux", "2.1903", 7}, {"alinux", "4", 9},
		{"anolis", "8.8", 8}, {"anolis", "23", 9}, {"rocky", "9.4", 9},
		{"centos", "7", 7}, {"kylin", "V10", 8}, {"openEuler", "22.03", 0},
	}
	for _, c := range cases {
		if got := compatibleEL(c.id, c.version); got != c.want {
			t.Fatalf("compatibleEL(%s, %s) = %d, want %d", c.id, c.version, got, c.want)
		}
	}
}

func TestPreludeMapsEPELToCompatibleRelease(t *testing.T) {
	for _, want := range []string{`alinux) case "$ELV" in 2) EL=7;; 3) EL=8;;`, `mirrors.aliyun.com/epel/$EL/Everything`, "skip_if_unavailable=True", "epel_fix || repo_fix"} {
		if !strings.Contains(prelude, want) {
			t.Fatalf("install prelude lacks %q", want)
		}
	}
}
