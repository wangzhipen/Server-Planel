package main

import "testing"

func TestParseDirectFileRootsKeepsHostScopedAbsoluteValuesForRuntimeValidation(t *testing.T) {
	roots := parseDirectFileRoots("linux=/srv/panel| /var/www ;windows=C:/panel;ignored;linux=/tmp")
	if len(roots["linux"]) != 3 || roots["linux"][0] != "/srv/panel" || roots["linux"][1] != "/var/www" || roots["linux"][2] != "/tmp" {
		t.Fatalf("linux roots = %#v", roots["linux"])
	}
	if len(roots["windows"]) != 1 || roots["windows"][0] != "C:/panel" {
		t.Fatalf("windows roots = %#v", roots["windows"])
	}
}

func TestTLSFilesRequireCertificateAndKeyTogether(t *testing.T) {
	t.Setenv("PANEL_V4_ENV", "development")
	t.Setenv("PANEL_V4_ALLOW_HTTP", "1")
	t.Setenv("PANEL_V4_TLS_CERT_FILE", "")
	t.Setenv("PANEL_V4_TLS_KEY_FILE", "")
	if certificate, key, err := tlsFiles(); err != nil || certificate != "" || key != "" {
		t.Fatalf("empty TLS configuration = %q %q %v", certificate, key, err)
	}
	t.Setenv("PANEL_V4_TLS_CERT_FILE", "test-cert.pem")
	if _, _, err := tlsFiles(); err == nil {
		t.Fatal("certificate without key must fail")
	}
	t.Setenv("PANEL_V4_TLS_KEY_FILE", "test-key.pem")
	if certificate, key, err := tlsFiles(); err != nil || certificate != "test-cert.pem" || key != "test-key.pem" {
		t.Fatalf("complete TLS configuration = %q %q %v", certificate, key, err)
	}
}

func TestTLSFilesFailClosedOutsideExplicitHTTPDevelopmentMode(t *testing.T) {
	t.Setenv("PANEL_V4_TLS_CERT_FILE", "")
	t.Setenv("PANEL_V4_TLS_KEY_FILE", "")
	t.Setenv("PANEL_V4_ENV", "production")
	t.Setenv("PANEL_V4_ALLOW_HTTP", "")
	if _, _, err := tlsFiles(); err == nil {
		t.Fatal("TLS must be required outside explicit development HTTP mode")
	}
}

func TestTLSFilesRejectDevelopmentHTTPWithoutExplicitOptIn(t *testing.T) {
	t.Setenv("PANEL_V4_TLS_CERT_FILE", "")
	t.Setenv("PANEL_V4_TLS_KEY_FILE", "")
	t.Setenv("PANEL_V4_ENV", "development")
	t.Setenv("PANEL_V4_ALLOW_HTTP", "")
	if _, _, err := tlsFiles(); err == nil {
		t.Fatal("development HTTP must require explicit opt-in")
	}
}
