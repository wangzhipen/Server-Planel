//go:build linux

package agentclient

import "testing"

func TestSoftwareInventoryUsesFixedReadOnlyCatalog(t *testing.T) {
	items := softwareInventory()
	known := map[string]bool{}
	for _, item := range items {
		if item.Category == "software" {
			known[item.Key] = true
		}
	}
	for _, name := range []string{"docker", "nginx", "mysql", "redis", "java", "node"} {
		if !known[name] {
			t.Fatalf("software catalog is missing %s", name)
		}
	}
}

// VMware on AMD reports the model as "17/68", which the overview showed
// alone (found in acceptance, r390). The vendor goes in front of a bare
// family/model; a real model name is kept as it is.
func TestCPUModelNamesTheVendorOfABareModel(t *testing.T) {
	cases := map[string]string{
		"vendor_id\t: AuthenticAMD\nmodel name\t: 17/68\n":                           "AMD 17/68",
		"vendor_id\t: GenuineIntel\nmodel name\t: 6/85\n":                            "Intel 6/85",
		"vendor_id\t: AuthenticAMD\nmodel name\t: AMD EPYC 7K62 48-Core Processor\n": "AMD EPYC 7K62 48-Core Processor",
		"Hardware\t: BCM2835\n":                                                      "BCM2835",
		"model name\t: 17/68\n":                                                      "17/68",
		"vendor_id\t: HygonGenuine\nmodel name\t: 24/0\n":                            "HygonGenuine 24/0",
		"": "",
	}
	for input, want := range cases {
		if got := cpuModelFrom(input); got != want {
			t.Errorf("%q: %q, want %q", input, got, want)
		}
	}
}
