package vmlab

import (
	"encoding/xml"
	"errors"
	"strings"
)

// parseDomainMachineCapabilities reads the default machine type reported by
// libvirt for the selected host architecture and virtualization backend. VM
// XML must use this host-reported value; hard-coding a newer QEMU machine name
// makes otherwise valid hosts fail only after libvirt has defined a domain.
func parseDomainMachineCapabilities(output string) (string, error) {
	var capabilities struct {
		Domain  string `xml:"domain"`
		Machine string `xml:"machine"`
		Arch    string `xml:"arch"`
	}
	if err := xml.Unmarshal([]byte(output), &capabilities); err != nil {
		return "", errors.New("invalid libvirt domain capabilities")
	}
	machine := strings.TrimSpace(capabilities.Machine)
	if capabilities.Domain != "kvm" || capabilities.Arch != "x86_64" || !validDomainMachineName(machine) {
		return "", errors.New("libvirt did not report a supported x86_64 KVM machine type")
	}
	return machine, nil
}

func validDomainMachineName(value string) bool {
	if len(value) == 0 || len(value) > 80 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '.' || char == '_' || char == '+' || char == '-' {
			continue
		}
		return false
	}
	return true
}
