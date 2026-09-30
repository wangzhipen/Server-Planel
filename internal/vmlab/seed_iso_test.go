package vmlab

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestNoCloudISOGeneratorIncludesAllFixedCloudInitFiles(t *testing.T) {
	seedDir := filepath.Join("vm data", "instances", "instance-id", "seed")
	seedISO := filepath.Join(seedDir, "seed.iso")
	want := []string{
		"-output", seedISO,
		"-volid", "cidata",
		"-joliet",
		"-rock",
		"-graft-points",
		"user-data=" + filepath.Join(seedDir, "user-data"),
		"meta-data=" + filepath.Join(seedDir, "meta-data"),
		"network-config=" + filepath.Join(seedDir, "network-config"),
	}
	if got := noCloudISOGeneratorArgs(seedDir, seedISO); !reflect.DeepEqual(got, want) {
		t.Fatalf("noCloudISOGeneratorArgs() = %#v, want %#v", got, want)
	}
}

func TestNoCloudSMBIOSXMLForcesEarlyDatasourceDetection(t *testing.T) {
	want := "<sysinfo type='smbios'><system><entry name='serial'>ds=nocloud</entry></system></sysinfo>"
	if got := noCloudSMBIOSXML(); got != want {
		t.Fatalf("noCloudSMBIOSXML() = %q, want %q", got, want)
	}
}
