package plugin

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const signedManifest = `{"name":"Metrics","version":"1.0.0","description":"Read-only metrics","type":"monitoring","frontend":true,"permissions":["host.read"]}`

func testKey(t *testing.T, seed byte) (ed25519.PrivateKey, string) {
	t.Helper()
	key := ed25519.NewKeyFromSeed([]byte(strings.Repeat(string(rune('a'+seed)), ed25519.SeedSize)))
	return key, base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

func signedPackage(t *testing.T, key ed25519.PrivateKey, publisher, manifest string) []byte {
	t.Helper()
	data, err := SignManifest(key, publisher, []byte(manifest))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSignedPackageVerifiesAgainstTrustedPublisher(t *testing.T) {
	key, public := testKey(t, 0)
	policy := TrustPolicy{Publishers: []Publisher{{Name: "acme", PublicKey: public}}}
	manifest, pkg, err := OpenPackage(signedPackage(t, key, "acme", signedManifest))
	if err != nil || pkg == nil || string(manifest) != signedManifest {
		t.Fatalf("package = %q %+v %v", manifest, pkg, err)
	}
	check := policy.Check(manifest, pkg)
	if check.State != SignatureVerified || check.Publisher != "acme" || policy.Allow(check) != nil {
		t.Fatalf("check = %+v", check)
	}
	if _, err := ParseManifest(manifest); err != nil {
		t.Fatal(err)
	}
}

func TestTamperedManifestIsAlwaysRefused(t *testing.T) {
	key, public := testKey(t, 0)
	policy := TrustPolicy{Publishers: []Publisher{{Name: "acme", PublicKey: public}}}
	var pkg Package
	if err := json.Unmarshal(signedPackage(t, key, "acme", signedManifest), &pkg); err != nil {
		t.Fatal(err)
	}
	pkg.Manifest = strings.Replace(pkg.Manifest, "host.read", "host.write", 1)
	data, _ := json.Marshal(pkg)
	manifest, opened, err := OpenPackage(data)
	if err != nil {
		t.Fatal(err)
	}
	check := policy.Check(manifest, opened)
	if check.State != SignatureInvalid || !errors.Is(policy.Allow(check), ErrBadSignature) {
		t.Fatalf("tampered check = %+v", check)
	}
	// Signed with another key under a trusted name.
	other, _ := testKey(t, 1)
	manifest, opened, _ = OpenPackage(signedPackage(t, other, "acme", signedManifest))
	if check := policy.Check(manifest, opened); check.State != SignatureInvalid {
		t.Fatalf("foreign key check = %+v", check)
	}
	// Garbage signature.
	pkg.Manifest, pkg.Signature = signedManifest, "not-base64!"
	data, _ = json.Marshal(pkg)
	manifest, opened, _ = OpenPackage(data)
	if check := policy.Check(manifest, opened); check.State != SignatureInvalid {
		t.Fatalf("garbage signature check = %+v", check)
	}
}

func TestUnsignedAndUnknownPublisherFollowPolicy(t *testing.T) {
	key, _ := testKey(t, 0)
	manifest, pkg, err := OpenPackage([]byte(signedManifest))
	if err != nil || pkg != nil {
		t.Fatalf("bare manifest opened as %+v %v", pkg, err)
	}
	open := TrustPolicy{}
	strict := TrustPolicy{RequireSigned: true}
	unsigned := open.Check(manifest, pkg)
	if unsigned.State != SignatureUnsigned || open.Allow(unsigned) != nil || !errors.Is(strict.Allow(unsigned), ErrUnsignedRefused) {
		t.Fatalf("unsigned = %+v", unsigned)
	}
	manifest, pkg, _ = OpenPackage(signedPackage(t, key, "stranger", signedManifest))
	unknown := open.Check(manifest, pkg)
	if unknown.State != SignatureUnknownPublisher || unknown.Publisher != "stranger" || open.Allow(unknown) != nil || !errors.Is(strict.Allow(unknown), ErrUnsignedRefused) {
		t.Fatalf("unknown = %+v", unknown)
	}
	// YAML manifests are still accepted unsigned.
	if manifest, pkg, err := OpenPackage([]byte("name: Metrics\nversion: 1.0.0\n")); err != nil || pkg != nil || !strings.HasPrefix(string(manifest), "name:") {
		t.Fatalf("yaml = %q %+v %v", manifest, pkg, err)
	}
}

func TestOpenPackageRejectsBrokenInput(t *testing.T) {
	for _, input := range []string{"", "   ", `{"format":"server-panel-plugin/1","publisher":"acme","manifest":"","signature":"x"}`} {
		if _, _, err := OpenPackage([]byte(input)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("OpenPackage(%q) err = %v", input, err)
		}
	}
	key, _ := testKey(t, 0)
	if _, err := SignManifest(key, "Bad Name", []byte(signedManifest)); !errors.Is(err, ErrBadPublisher) {
		t.Fatalf("bad publisher name err = %v", err)
	}
	if _, err := SignManifest(key, "acme", []byte(`{"name":""}`)); err == nil {
		t.Fatal("an invalid manifest was signed")
	}
}

func TestNormalizePublishers(t *testing.T) {
	_, a := testKey(t, 0)
	_, b := testKey(t, 1)
	then := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := then.Add(time.Hour)
	items, err := NormalizePublishers([]Publisher{{Name: " ACME ", PublicKey: a}, {Name: "beta", PublicKey: b}}, []Publisher{{Name: "acme", PublicKey: a, AddedAt: then}}, now)
	if err != nil || len(items) != 2 || items[0].Name != "acme" || !items[0].AddedAt.Equal(then) || !items[1].AddedAt.Equal(now) {
		t.Fatalf("items = %+v %v", items, err)
	}
	for _, bad := range [][]Publisher{
		{{Name: "acme", PublicKey: "short"}},
		{{Name: "has space", PublicKey: a}},
		{{Name: "acme", PublicKey: a}, {Name: "acme", PublicKey: b}},
		{{Name: "acme", PublicKey: a}, {Name: "other", PublicKey: a}},
	} {
		if _, err := NormalizePublishers(bad, nil, now); !errors.Is(err, ErrBadPublisher) {
			t.Fatalf("NormalizePublishers(%+v) err = %v", bad, err)
		}
	}
	if KeyFingerprint(a) == "" || KeyFingerprint(a) == KeyFingerprint(b) || KeyFingerprint("x") != "" {
		t.Fatal("fingerprints")
	}
}
