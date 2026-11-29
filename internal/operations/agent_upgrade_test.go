package operations

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The Windows Agent upgrade failed: the download went through the machine's
// proxy, which cut the TLS handshake, and the certificate callback was a
// PowerShell script block, which has no runspace on the download thread
// (found in acceptance, r386).
func TestWindowsAgentUpgradeDownloadsDirectlyWithACompiledCallback(t *testing.T) {
	worker, err := WindowsAgentUpgradeWorker(protocol.OperationRequest{Action: "upgrade", Name: strings.Repeat("ab", 32)})
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"Invoke-WebRequest", "ServerCertificateValidationCallback = {", "\t"} {
		if strings.Contains(worker, banned) {
			t.Fatalf("worker still contains %q", banned)
		}
	}
	for _, needed := range []string{"request.Proxy = null;", "request.ServerCertificateValidationCallback = delegate { return true; };", "[ServerPanelAgentDownload]::Fetch(", "Restore-Agent", "agent-upgrade.status", strings.Repeat("AB", 32)} {
		if !strings.Contains(worker, needed) {
			t.Fatalf("worker lacks %q", needed)
		}
	}
	// The here-string must close at the start of a line or PowerShell does not end it.
	if !strings.Contains(worker, "\n\"@\n") {
		t.Fatal("the C# here-string is not closed at column 0")
	}
	if _, err := WindowsAgentUpgradeWorker(protocol.OperationRequest{Action: "upgrade", Name: "not-a-digest"}); err == nil {
		t.Fatal("an invalid digest must be refused")
	}
}
