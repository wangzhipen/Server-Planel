package vmlab

import "testing"

func TestParseDomainMachineCapabilities(t *testing.T) {
	got, err := parseDomainMachineCapabilities(`<domainCapabilities><path>/usr/libexec/qemu-kvm</path><domain>kvm</domain><machine>pc-i440fx-rhel7.0.0</machine><arch>x86_64</arch></domainCapabilities>`)
	if err != nil || got != "pc-i440fx-rhel7.0.0" {
		t.Fatalf("machine = %q, err = %v; want host-supported machine", got, err)
	}
}

func TestParseDomainMachineCapabilitiesFailsClosed(t *testing.T) {
	for _, output := range []string{
		`<domainCapabilities><domain>kvm</domain><machine></machine><arch>x86_64</arch></domainCapabilities>`,
		`<domainCapabilities><domain>kvm</domain><machine>../q35</machine><arch>x86_64</arch></domainCapabilities>`,
		`<domainCapabilities><domain>qemu</domain><machine>pc</machine><arch>x86_64</arch></domainCapabilities>`,
		`<domainCapabilities><domain>kvm</domain><machine>pc</machine><arch>aarch64</arch></domainCapabilities>`,
		`not xml`,
	} {
		if _, err := parseDomainMachineCapabilities(output); err == nil {
			t.Fatalf("invalid machine capabilities were accepted: %q", output)
		}
	}
}
