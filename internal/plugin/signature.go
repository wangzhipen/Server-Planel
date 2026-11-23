package plugin

// Plugin source signing. A publisher signs the exact bytes of a manifest
// with an Ed25519 key and ships a package: the manifest text, the
// publisher's name and the signature. Administrators trust publishers by
// adding their public keys; a package whose signature does not match a
// trusted key is refused, and a policy can refuse unsigned plugins too.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// PackageFormat marks a signed plugin package.
const PackageFormat = "server-panel-plugin/1"

const (
	SignatureUnsigned         = "unsigned"
	SignatureVerified         = "verified"
	SignatureInvalid          = "invalid"
	SignatureUnknownPublisher = "unknownPublisher"
)

var (
	// ErrBadSignature is a package whose signature does not match the
	// trusted key of the publisher it names.
	ErrBadSignature = errors.New("plugin signature does not match")
	// ErrUnsignedRefused is an unsigned or unverifiable package while the
	// policy requires signed plugins.
	ErrUnsignedRefused = errors.New("signed plugins required")
	// ErrBadPublisher is a trusted publisher entry that can't be used.
	ErrBadPublisher = errors.New("invalid publisher")
)

// Package is a signed plugin package as publishers ship it.
type Package struct {
	Format    string `json:"format"`
	Publisher string `json:"publisher"`
	Manifest  string `json:"manifest"`
	Signature string `json:"signature"`
}

// Publisher is a publisher an administrator trusts.
type Publisher struct {
	Name      string    `json:"name"`
	PublicKey string    `json:"publicKey"`
	AddedAt   time.Time `json:"addedAt"`
}

// Signer records who signed an installed plugin.
type Signer struct {
	Publisher string    `json:"publisher"`
	Version   string    `json:"version"`
	At        time.Time `json:"at"`
}

// TrustPolicy is the stored signing policy.
type TrustPolicy struct {
	RequireSigned bool              `json:"requireSigned"`
	Publishers    []Publisher       `json:"publishers"`
	Signers       map[string]Signer `json:"signers,omitempty"`
}

// SignatureCheck is what verifying a package found.
type SignatureCheck struct {
	State     string `json:"state"`
	Publisher string `json:"publisher,omitempty"`
}

var publisherName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// OpenPackage takes what an administrator pasted or uploaded: a signed
// package or a bare manifest. It returns the manifest bytes and, for a
// package, its signature.
func OpenPackage(text []byte) ([]byte, *Package, error) {
	trimmed := bytes.TrimSpace(text)
	if len(trimmed) == 0 {
		return nil, nil, fmt.Errorf("%w: empty manifest", ErrInvalid)
	}
	var probe struct {
		Format *string `json:"format"`
	}
	// A manifest may be YAML; only a JSON object can be a package.
	if err := json.Unmarshal(trimmed, &probe); err != nil || probe.Format == nil || *probe.Format != PackageFormat {
		return trimmed, nil, nil
	}
	var pkg Package
	if err := json.Unmarshal(trimmed, &pkg); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if strings.TrimSpace(pkg.Manifest) == "" {
		return nil, nil, fmt.Errorf("%w: the package has no manifest", ErrInvalid)
	}
	return []byte(pkg.Manifest), &pkg, nil
}

// Check verifies a package's signature against the trusted publishers.
func (p TrustPolicy) Check(manifest []byte, pkg *Package) SignatureCheck {
	if pkg == nil {
		return SignatureCheck{State: SignatureUnsigned}
	}
	name := strings.ToLower(strings.TrimSpace(pkg.Publisher))
	key := p.key(name)
	if key == nil {
		return SignatureCheck{State: SignatureUnknownPublisher, Publisher: name}
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pkg.Signature))
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, manifest, sig) {
		return SignatureCheck{State: SignatureInvalid, Publisher: name}
	}
	return SignatureCheck{State: SignatureVerified, Publisher: name}
}

// Allow says whether the policy lets a package with this check install.
func (p TrustPolicy) Allow(check SignatureCheck) error {
	switch {
	case check.State == SignatureInvalid:
		return ErrBadSignature
	case p.RequireSigned && check.State != SignatureVerified:
		return ErrUnsignedRefused
	}
	return nil
}

func (p TrustPolicy) key(name string) ed25519.PublicKey {
	for _, publisher := range p.Publishers {
		if publisher.Name == name {
			key, err := DecodePublicKey(publisher.PublicKey)
			if err == nil {
				return key
			}
		}
	}
	return nil
}

// NormalizePublishers checks a new list of trusted publishers, keeping the
// date each existing one was added.
func NormalizePublishers(items []Publisher, previous []Publisher, now time.Time) ([]Publisher, error) {
	added := map[string]time.Time{}
	for _, item := range previous {
		added[item.Name+"\x00"+item.PublicKey] = item.AddedAt
	}
	result := make([]Publisher, 0, len(items))
	names, keys := map[string]bool{}, map[string]bool{}
	for _, item := range items {
		name := strings.ToLower(strings.TrimSpace(item.Name))
		if !publisherName.MatchString(name) {
			return nil, fmt.Errorf("%w: %q is not a valid publisher name", ErrBadPublisher, item.Name)
		}
		key, err := DecodePublicKey(item.PublicKey)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrBadPublisher, name, err)
		}
		encoded := base64.StdEncoding.EncodeToString(key)
		if names[name] || keys[encoded] {
			return nil, fmt.Errorf("%w: %s is listed twice", ErrBadPublisher, name)
		}
		names[name], keys[encoded] = true, true
		at, ok := added[name+"\x00"+encoded]
		if !ok {
			at = now.UTC()
		}
		result = append(result, Publisher{Name: name, PublicKey: encoded, AddedAt: at})
	}
	return result, nil
}

// DecodePublicKey reads a base64 Ed25519 public key.
func DecodePublicKey(value string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("the public key must be 32 bytes in base64")
	}
	return ed25519.PublicKey(raw), nil
}

// KeyFingerprint is a short, comparable form of a public key.
func KeyFingerprint(value string) string {
	key, err := DecodePublicKey(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:8])
}

// SignManifest builds a signed package; publishers use it through
// cmd/pluginsign.
func SignManifest(key ed25519.PrivateKey, publisher string, manifest []byte) ([]byte, error) {
	if !publisherName.MatchString(publisher) {
		return nil, fmt.Errorf("%w: %q is not a valid publisher name", ErrBadPublisher, publisher)
	}
	if _, err := ParseManifest(manifest); err != nil {
		return nil, err
	}
	pkg := Package{Format: PackageFormat, Publisher: publisher, Manifest: string(manifest), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, manifest))}
	return json.MarshalIndent(pkg, "", "  ")
}
