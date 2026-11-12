package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/plugin"
)

func TestKeygenAndSignProduceAVerifiablePackage(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "acme.key")
	var public bytes.Buffer
	if err := run([]string{"keygen", "-key", key}, &public); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"keygen", "-key", key}, &bytes.Buffer{}); err == nil {
		t.Fatal("keygen overwrote an existing key")
	}
	manifest := filepath.Join(dir, "manifest.json")
	os.WriteFile(manifest, []byte(`{"name":"Metrics","version":"1.0.0","type":"monitoring","frontend":true}`), 0o600)
	var signed bytes.Buffer
	if err := run([]string{"sign", "-key", key, "-publisher", "acme", manifest}, &signed); err != nil {
		t.Fatal(err)
	}
	data, pkg, err := plugin.OpenPackage(signed.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	policy := plugin.TrustPolicy{Publishers: []plugin.Publisher{{Name: "acme", PublicKey: strings.TrimSpace(public.String())}}}
	if check := policy.Check(data, pkg); check.State != plugin.SignatureVerified {
		t.Fatalf("check = %+v", check)
	}
	if err := run([]string{"sign", "-key", manifest, "-publisher", "acme", manifest}, &bytes.Buffer{}); err == nil {
		t.Fatal("signed with a file that is not a key")
	}
	if err := run([]string{"sign", "-key", key, manifest}, &bytes.Buffer{}); err == nil {
		t.Fatal("signed without a publisher")
	}
}
