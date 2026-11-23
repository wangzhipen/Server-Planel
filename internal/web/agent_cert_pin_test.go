package web

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// A script block as the certificate callback fails in Windows PowerShell 5.1
// when .NET validates on a thread without a runspace ("the underlying
// connection was closed"), so the pin is compiled C#.
func TestWindowsCertPinIsCompiled(t *testing.T) {
	pin := windowsCertPin("54709C81235672E4406DB8A476D5B0AF3F49C026")
	for _, required := range []string{"Add-Type -TypeDefinition", "[ServerPanelCertPin]::Thumbprint='54709C81235672E4406DB8A476D5B0AF3F49C026'", "ServerCertificateValidationCallback=[ServerPanelCertPin]::Callback"} {
		if !strings.Contains(pin, required) {
			t.Fatalf("missing %q in %s", required, pin)
		}
	}
	if strings.Contains(windowsCertPinType, "'") {
		t.Fatal("the C# source must not contain a single quote")
	}
	t.Setenv("PANEL_V4_WINDOWS_AGENT_URI", "http://panel.example/agent.exe")
	t.Setenv("PANEL_V4_WINDOWS_AGENT_SHA256", strings.Repeat("a", 64))
	command := NewServer(NewTestServices()).windowsInstallCommand(httptest.NewRequest("GET", "http://panel.example/", nil), "token", "", "")
	for _, required := range []string{"-NoProxy", "DefaultWebProxy=New-Object Net.WebProxy", "[Net.WebRequest]::DefaultWebProxy=$dp"} {
		if !strings.Contains(command, required) {
			t.Fatalf("missing %q in %s", required, command)
		}
	}
	if out := os.Getenv("SP_WRITE_INSTALL_COMMAND"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Replace(command, "& powershell.exe", windowsCertPin("54709C81235672E4406DB8A476D5B0AF3F49C026")+"& powershell.exe", 1)), 0o600)
	}
}

func TestInstallerPinIsCompiled(t *testing.T) {
	body, err := os.ReadFile("../../deploy/agent/install-windows.ps1")
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if !strings.Contains(text, "[ServerPanelCertPin]::Callback") || strings.Contains(text, "ServerCertificateValidationCallback = { param") {
		t.Fatal("install-windows.ps1 must pin with the compiled callback")
	}
}
